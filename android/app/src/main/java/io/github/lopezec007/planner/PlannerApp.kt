// Application: owns the object graph (no DI framework) and configures
// WorkManager by hand so workers can reach the graph.
package io.github.lopezec007.planner

import android.app.Application
import android.content.Context
import androidx.work.Configuration
import io.github.lopezec007.planner.attach.Outbox
import io.github.lopezec007.planner.burrow.BurrowLink
import io.github.lopezec007.planner.burrow.DeviceBurrow
import io.github.lopezec007.planner.burrow.LinkStore
import io.github.lopezec007.planner.burrow.Linked
import io.github.lopezec007.planner.data.api.PlannerApi
import io.github.lopezec007.planner.data.db.PlannerDatabase
import io.github.lopezec007.planner.data.repo.PlannerRepository
import io.github.lopezec007.planner.data.sync.SyncEngine
import io.github.lopezec007.planner.data.sync.SyncScheduler
import io.github.lopezec007.planner.notify.DueNotifier
import io.github.lopezec007.planner.prefs.Prefs
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.flow.distinctUntilChanged
import kotlinx.coroutines.flow.map
import kotlinx.coroutines.launch

class Graph(app: Application) {
    val scope = CoroutineScope(SupervisorJob() + Dispatchers.Default)
    val prefs = Prefs(app)
    val db = PlannerDatabase.build(app)
    val outbox = Outbox(app)

    /** The API for the configured server; rebuilt when the address or the API token changes. */
    @Volatile private var api: PlannerApi? = null
    @Volatile private var apiKey: Triple<String, String, Boolean> = Triple("", "", false)

    fun api(): PlannerApi? = api

    private fun setServer(url: String, token: String, viaBurrow: Boolean) {
        val key = Triple(url, token, viaBurrow)
        if (key == apiKey) return
        apiKey = key
        // What Burrow gave is sent through the link, which can replace it
        // when the server refuses it (and starts from what is stored, until
        // Burrow has been asked); what was typed is sent as it is.
        if (viaBurrow) burrow.use(token)
        // The stored address always has its scheme, so nothing is guessed here.
        api = PlannerApi.parseBaseUrl(url)?.let { if (viaBurrow) PlannerApi(it, burrow) else PlannerApi(it, token) }
    }

    val syncEngine = SyncEngine(db, { api })

    /** The Burrow app on this phone, and the app's tie to it when Setup was done through it. */
    val burrowApp = DeviceBurrow(app)
    val burrow = BurrowLink(
        burrowApp,
        object : LinkStore {
            override suspend fun current() = prefs.current().let { Linked(it.viaBurrow, it.serverUrl, it.apiToken, it.accountId, it.burrowUser) }
            override suspend fun save(serverUrl: String, token: String, userId: Long, userName: String) =
                prefs.setBurrow(serverUrl, token, userId, userName).let { }
            override suspend fun forgetToken() = prefs.forgetToken().let { }
        },
        // As when Setup points the app at another address: the local copy
        // and the queue belong to the server they came from.
        onServerChanged = { syncEngine.reset() },
    )
    private var burrowWatch: AutoCloseable? = null
    val scheduler = SyncScheduler(app, syncEngine, scope)
    val repo = PlannerRepository(db, syncEngine, scheduler, outbox, app.cacheDir, { api })
    val notifier = DueNotifier(app)

    init {
        scope.launch {
            prefs.flow.map { Triple(it.serverUrl, it.apiToken, it.viaBurrow) }.distinctUntilChanged().collect { (url, token, viaBurrow) ->
                setServer(url, token, viaBurrow)
                if (url.isNotBlank()) {
                    scheduler.ensurePeriodic()
                    scheduler.requestNow()
                }
            }
        }
        // While the app is connected through Burrow: ask it now (a sign-out,
        // another user or a new token since the app last ran), and again
        // whenever it says its account changed.
        scope.launch {
            prefs.flow.map { it.viaBurrow }.distinctUntilChanged().collect { viaBurrow ->
                burrowWatch?.close()
                burrowWatch = null
                if (viaBurrow) {
                    // Another token (or none any more) is another server
                    // setting, which starts a sync by itself (above).
                    burrowWatch = burrowApp.observe { scope.launch { burrow.refresh() } }
                    burrow.refresh()
                }
            }
        }
        scope.launch {
            prefs.flow.map { Triple(it.notifyEnabled, it.notifyHour, it.notifyMinute) }.distinctUntilChanged().collect { (on, h, m) ->
                notifier.schedule(on, h, m)
            }
        }
    }
}

class PlannerApp : Application(), Configuration.Provider {
    lateinit var graph: Graph
        private set

    override fun onCreate() {
        super.onCreate()
        graph = Graph(this)
        graph.notifier.ensureChannel()
    }

    override val workManagerConfiguration: Configuration
        get() = Configuration.Builder().setMinimumLoggingLevel(android.util.Log.INFO).build()

    companion object {
        fun graph(context: Context): Graph = (context.applicationContext as PlannerApp).graph
    }
}
