// The queue replay against a fake server: temporary ids are remapped, a
// 4xx drops one op and the rest still go, a network failure keeps the
// queue, and so do a refused API token (401) and a portal whose planner is
// down (502); a pull replaces the local copy, scratch pad edits collapse to
// one queued op per pad, and what a queue written by 1.1 holds about users
// is discarded without being sent. Runs on Robolectric so Room
// can be used in-memory; a plain Application keeps the app's own Graph out.
package io.github.lopezec007.planner.data.sync

import android.app.Application
import android.content.Context
import androidx.room.Room
import androidx.test.core.app.ApplicationProvider
import io.github.lopezec007.planner.attach.Outbox
import io.github.lopezec007.planner.data.api.PlannerApi
import io.github.lopezec007.planner.data.db.ItemEntity
import io.github.lopezec007.planner.data.db.PlannerDatabase
import io.github.lopezec007.planner.data.model.ItemType
import io.github.lopezec007.planner.data.model.ScratchScope
import io.github.lopezec007.planner.data.model.Status
import io.github.lopezec007.planner.data.repo.ItemPatch
import io.github.lopezec007.planner.data.repo.PlannerRepository
import io.github.lopezec007.planner.data.repo.set
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.cancel
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.runBlocking
import kotlinx.serialization.builtins.serializer
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import okhttp3.mockwebserver.Dispatcher
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer
import okhttp3.mockwebserver.RecordedRequest
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config
import java.io.IOException

@RunWith(RobolectricTestRunner::class)
@Config(sdk = [36], application = Application::class)
class SyncEngineTest {
    private lateinit var db: PlannerDatabase
    private lateinit var server: MockWebServer
    private lateinit var engine: SyncEngine
    private lateinit var repo: PlannerRepository
    private lateinit var scope: CoroutineScope
    private var api: PlannerApi? = null

    /** A tiny fake planner: items are stored by id and title; new ids start at 100. */
    private val items = LinkedHashMap<Long, String>()
    private var nextId = 100L

    /** The scratch pads by scope ("global", "user:1"); each PUT gets a new stamp. */
    private val scratch = HashMap<String, String>()
    private var scratchStamp = 0

    private fun scratchJson(scope: String) =
        """{"text":${Json.encodeToString(String.serializer(), scratch[scope] ?: "")},"updated_at":"${if (scope in scratch) "2026-10-21T10:00:0${scratchStamp}Z" else ""}"}"""
    private val requests = ArrayList<RecordedRequest>()

    /** The body of each request in [requests], read before a handler consumes it. */
    private val bodies = HashMap<RecordedRequest, String>()
    private val RecordedRequest.sent: String get() = bodies[this] ?: ""

    /**
     * Puts an op in the queue as it is, without the repository: no sync is
     * scheduled behind the test's back (the repository asks for one 400 ms
     * after every change), so tests that count attempts and requests over
     * several cycles are not raced by it.
     */
    private suspend fun queue(op: Op) = queueRaw(Op.encode(op))
    private suspend fun queueRaw(payload: String) {
        db.pendingOps().insert(io.github.lopezec007.planner.data.db.PendingOpEntity(payload = payload, createdAt = 0))
    }
    private fun retitle(id: Long, title: String) = Op.PatchItem(id, kotlinx.serialization.json.buildJsonObject { put("title", kotlinx.serialization.json.JsonPrimitive(title)) })

    private fun itemJson(id: Long, title: String) =
        """{"id":$id,"type":"task","key":"T-$id","num":$id,"parent_id":1,"title":"$title","description":"",
            "owner_id":null,"assignee_id":null,"status":"todo","start_date":null,"start_firm":false,"end_date":null,"end_firm":false,
            "urgency":5,"importance":5,"blocked":false,"color":"","sort_order":0,"created_at":"c","updated_at":"u","closed_at":null,
            "blocked_by":[],"blocks":[],"attachments":[]}"""

    private fun entity(id: Long, title: String) = ItemEntity(
        id = id, type = "task", key = "T-$id", num = id, parentId = 1, title = title, description = "", ownerId = null,
        assigneeId = null, status = "todo", startDate = null, startFirm = false, endDate = null, endFirm = false,
        urgency = 5, importance = 5, blocked = false, color = "", sortOrder = 0, createdAt = "", updatedAt = "",
        closedAt = null, blockedBy = "[]", blocks = "[]",
    )

    /** As the Burrow portal in front: when set, only requests carrying this token get through (401 otherwise). */
    private var requiredToken: String? = null

    /** The next write of an item is answered with this status instead, once. */
    private var failNextWrite: Int? = null

    private fun connect(token: String = "") {
        api = PlannerApi(PlannerApi.parseBaseUrl(server.url("/").toString())!!, token)
    }

    @Before
    fun setUp() {
        val context = ApplicationProvider.getApplicationContext<Context>()
        db = Room.inMemoryDatabaseBuilder(context, PlannerDatabase::class.java).allowMainThreadQueries().build()
        server = MockWebServer()
        server.dispatcher = object : Dispatcher() {
            override fun dispatch(request: RecordedRequest): MockResponse {
                requests.add(request)
                bodies[request] = request.body.clone().readUtf8()
                val path = request.path ?: ""
                val json = MockResponse().setHeader("Content-Type", "application/json")
                requiredToken?.let { t ->
                    if (request.getHeader("Authorization") != "Bearer $t") {
                        return json.setResponseCode(401).setHeader("WWW-Authenticate", "Bearer").setBody("""{"error":"not logged in"}""")
                    }
                }
                if (path.startsWith("/api/items") && request.method != "GET") {
                    failNextWrite?.let { code ->
                        failNextWrite = null
                        return json.setResponseCode(code).setBody("""{"error":"planner is not answering"}""")
                    }
                }
                return when {
                    path == "/api/version" -> json.setBody("""{"version":"9.9.9","date":"d","build":"b"}""")
                    // Planner 2.0: users are Burrow's; only the chip label can be changed.
                    path == "/api/users" && request.method == "POST" -> json.setResponseCode(405).setBody("""{"error":"users are managed in Burrow"}""")
                    Regex("/api/users/-?\\d+").matches(path) && request.method == "DELETE" -> json.setResponseCode(405).setBody("""{"error":"users are managed in Burrow"}""")
                    Regex("/api/users/-?\\d+").matches(path) && request.method == "PATCH" -> {
                        val body = Json.parseToJsonElement(bodies[request]!!).jsonObject
                        if (body.keys.any { it != "short" && it != "hotkey" }) json.setResponseCode(405).setBody("""{"error":"users are managed in Burrow"}""")
                        else json.setBody("""{"id":1,"name":"Evan","color":"#4e79a7","short":${body["short"]},"created_at":"c"}""")
                    }
                    path == "/api/users" && request.method == "GET" -> json.setBody("""[{"id":1,"name":"Evan","color":"#4e79a7","short":"EL","created_at":"c"}]""")
                    path == "/api/settings" -> json.setBody("""{"week_start":"6"}""")
                    path == "/api/items" && request.method == "GET" ->
                        json.setBody(items.entries.joinToString(",", "[", "]") { itemJson(it.key, it.value) })
                    path == "/api/items" && request.method == "POST" -> {
                        val body = request.body.readUtf8()
                        val title = Regex("\"title\":\"([^\"]*)\"").find(body)!!.groupValues[1]
                        val id = nextId++
                        items[id] = title
                        json.setResponseCode(201).setBody(itemJson(id, title))
                    }
                    path.startsWith("/api/items/") && request.method == "PATCH" -> {
                        val id = path.removePrefix("/api/items/").toLong()
                        if (id !in items) return json.setResponseCode(404).setBody("""{"error":"not found"}""")
                        val body = request.body.readUtf8()
                        Regex("\"title\":\"([^\"]*)\"").find(body)?.let { items[id] = it.groupValues[1] }
                        json.setBody(itemJson(id, items[id]!!))
                    }
                    path == "/api/dependencies" -> MockResponse().setResponseCode(204)
                    path == "/api/scratch" || Regex("/api/users/\\d+/scratch").matches(path) -> {
                        val scope = if (path == "/api/scratch") "global" else "user:" + path.removePrefix("/api/users/").removeSuffix("/scratch")
                        if (request.method == "PUT") {
                            val text = Json.parseToJsonElement(request.body.readUtf8()).jsonObject["text"]!!.jsonPrimitive.content
                            scratch[scope] = text
                            scratchStamp++
                        }
                        json.setBody(scratchJson(scope))
                    }
                    else -> json.setResponseCode(404).setBody("""{"error":"not found"}""")
                }
            }
        }
        server.start()
        connect()
        engine = SyncEngine(db, { api })
        scope = CoroutineScope(Dispatchers.Unconfined + Job())
        val scheduler = SyncScheduler(context, engine, scope)
        repo = PlannerRepository(db, engine, scheduler, Outbox(context), context.cacheDir, { api })
    }

    @After
    fun tearDown() {
        scope.cancel()
        server.shutdown()
        db.close()
    }

    @Test
    fun offlineCreateThenSyncRemapsTheTemporaryId() = runBlocking {
        api = null // offline: the repository still records everything
        val localId = repo.createItem(ItemType.TASK, "Clean vents", parentId = 1, status = Status.TODO)
        assertTrue(localId < 0)
        assertEquals("…", db.items().get(localId)!!.key)
        repo.patchItem(localId, ItemPatch(title = set("Clean the vents")))
        assertEquals(2, db.pendingOps().count())
        assertEquals(SyncResult.NotConfigured, engine.sync())

        connect()
        assertEquals(SyncResult.Done, engine.sync())

        assertEquals(0, db.pendingOps().count())
        assertNull(db.items().get(localId))
        val synced = db.items().get(100)!!
        assertEquals("Clean the vents", synced.title)
        assertEquals("T-100", synced.key)
        assertEquals(100L, engine.remappedIds.value[localId]) // open screens follow the new id through this
        // The queued patch went to the real id, not the temporary one.
        assertTrue(requests.any { it.method == "PATCH" && it.path == "/api/items/100" })
        assertEquals(SyncPhase.IDLE, engine.state.value.phase)
    }

    @Test
    fun clientErrorDropsOneOpAndIsLogged() = runBlocking {
        // 555 exists locally but was deleted on the server: its edit is refused (404) and dropped.
        db.items().insertAll(listOf(entity(555, "Ghost"), entity(7, "Real")))
        items[7] = "Real"
        repo.patchItem(555, ItemPatch(title = set("still here?")))
        repo.patchItem(7, ItemPatch(title = set("Renamed")))

        assertEquals(SyncResult.Done, engine.sync())
        assertEquals(0, db.pendingOps().count())
        val log = db.syncLog().observeRecent().first()
        assertEquals(1, log.size)
        assertTrue(log[0].summary.contains("edit item 555"))
        assertEquals("Renamed", items[7])
        // The pull afterwards reconciled: the ghost is gone locally too.
        assertNull(db.items().get(555))
    }

    @Test
    fun networkFailureKeepsTheQueue() = runBlocking {
        db.items().insertAll(listOf(entity(1, "One")))
        repo.patchItem(1, ItemPatch(title = set("x")))
        server.shutdown()
        val result = engine.sync()
        assertTrue(result is SyncResult.Offline)
        assertEquals(1, db.pendingOps().count())
        assertEquals(SyncPhase.OFFLINE, engine.state.value.phase)
        assertEquals("x", db.items().get(1)!!.title) // the optimistic edit stays
    }

    @Test
    fun scratchEditsCollapseIntoOneOpPerPadAndPushTheLastText() = runBlocking {
        api = null // typing offline
        repo.saveScratch(ScratchScope.GLOBAL, "a")
        repo.saveScratch(ScratchScope.GLOBAL, "ab")
        repo.saveScratch(ScratchScope.user(1), "mine")
        repo.saveScratch(ScratchScope.GLOBAL, "abc")
        assertEquals(2, db.pendingOps().count())
        assertEquals("abc", db.scratch().get("global")!!.text)
        assertEquals("", db.scratch().get("global")!!.updatedAt) // no server stamp yet
        assertTrue(repo.scratchQueued("global").first())

        connect()
        assertEquals(SyncResult.Done, engine.sync())
        assertEquals(0, db.pendingOps().count())
        val puts = requests.filter { it.method == "PUT" && it.path!!.endsWith("scratch") }
        assertEquals(listOf("/api/scratch", "/api/users/1/scratch"), puts.map { it.path })
        assertEquals("abc", scratch["global"])
        assertEquals("mine", scratch["user:1"])
        assertTrue(db.scratch().get("global")!!.updatedAt.isNotBlank())
        assertEquals(false, repo.scratchQueued("global").first())
    }

    @Test
    fun refreshKeepsAQueuedEditAndThePullTakesTheServerText() = runBlocking {
        scratch["global"] = "from server"
        api = null
        repo.saveScratch("global", "typed offline")
        connect()
        assertNull(repo.refreshScratch("global")) // answered, but the queued edit is the newer text
        assertEquals("typed offline", db.scratch().get("global")!!.text)

        assertEquals(SyncResult.Done, engine.sync())
        assertEquals("typed offline", scratch["global"])
        // Written elsewhere since: the next pull brings it into the cache.
        scratch["global"] = "edited elsewhere"
        assertEquals(SyncResult.Done, engine.sync())
        assertEquals("edited elsewhere", db.scratch().get("global")!!.text)
    }

    @Test
    fun refreshScratchFillsTheCacheAndReportsBeingOffline() = runBlocking {
        scratch["user:1"] = "notes"
        assertNull(repo.refreshScratch("user:1"))
        assertEquals("notes", db.scratch().get("user:1")!!.text)
        // The pull refreshes every pad shown so far, and the shared one always.
        assertEquals(SyncResult.Done, engine.sync())
        assertEquals(setOf("global", "user:1"), db.scratch().scopes().toSet())

        server.shutdown()
        assertTrue(repo.refreshScratch("user:1") is IOException)
        assertEquals("notes", db.scratch().get("user:1")!!.text)
    }

    @Test
    fun pullReplacesLocalTables() = runBlocking {
        db.items().insertAll(listOf(entity(9, "Stale local")))
        items[3] = "From server"
        assertEquals(SyncResult.Done, engine.sync())
        assertEquals(listOf("From server"), db.items().live().map { it.title })
        assertEquals("Evan", db.users().all().single().name)
        assertEquals("6", db.settings().all().single { it.key == "week_start" }.value)
        assertEquals("9.9.9", engine.state.value.serverVersion)
    }

    // ---- behind the Burrow portal: the API token

    @Test
    fun theTokenGoesWithEveryRequestOfACycle() = runBlocking {
        requiredToken = "t0ken"
        db.items().insertAll(listOf(entity(7, "Real")))
        items[7] = "Real"
        repo.patchItem(7, ItemPatch(title = set("Renamed")))
        repo.saveScratch(ScratchScope.GLOBAL, "note")
        connect(token = "t0ken")
        assertEquals(SyncResult.Done, engine.sync())
        assertEquals("Renamed", items[7])
        assertTrue(requests.size >= 6) // probe, two pushes, users, items, settings, the pad
        assertTrue(requests.all { it.getHeader("Authorization") == "Bearer t0ken" })
    }

    @Test
    fun aRefusedTokenKeepsTheQueueAndSaysSo() = runBlocking {
        requiredToken = "the-right-one"
        db.items().insertAll(listOf(entity(7, "Renamed offline"))) // the optimistic edit
        items[7] = "Real"
        queue(retitle(7, "Renamed offline"))
        queue(Op.PutScratch(ScratchScope.GLOBAL, "typed offline"))

        // A wrong token, and none at all: nothing is dropped, nothing counted against the ops.
        for (token in listOf("wrong", "")) {
            connect(token)
            val result = engine.sync()
            assertEquals(
                SyncResult.Failed(if (token.isEmpty()) "the server asks for an API token" else "the server refused the API token"),
                result,
            )
            assertEquals(2, db.pendingOps().count())
            assertTrue(db.pendingOps().all().all { it.attempts == 0 })
            assertEquals((result as SyncResult.Failed).reason, engine.state.value.lastError)
            assertEquals(2, engine.state.value.pending)
            assertEquals("Renamed offline", db.items().get(7)!!.title) // not pulled over
        }
        assertEquals("Real", items[7])
        assertTrue(db.syncLog().observeRecent().first().isEmpty())

        // With the token put right, what was queued goes.
        connect("the-right-one")
        assertEquals(SyncResult.Done, engine.sync())
        assertEquals(0, db.pendingOps().count())
        assertEquals("Renamed offline", items[7])
        assertEquals("typed offline", scratch["global"])
        assertNull(engine.state.value.lastError)
    }

    @Test
    fun aTokenDeletedMidPushStopsThereWithoutDroppingAnything() = runBlocking {
        // The probe gets through; the token stops being good before the first op.
        db.items().insertAll(listOf(entity(7, "Two")))
        items[7] = "Real"
        queue(retitle(7, "One"))
        queue(retitle(7, "Two"))
        connect("t0ken")
        failNextWrite = 401
        val result = engine.sync()
        assertEquals(SyncResult.Failed("the server refused the API token"), result)
        assertEquals(2, db.pendingOps().count())
        assertTrue(db.pendingOps().all().all { it.attempts == 0 })
        assertTrue(db.syncLog().observeRecent().first().isEmpty())
        assertEquals(1, requests.count { it.method == "PATCH" }) // the second op was not tried out of order
        assertEquals(0, requests.count { it.method == "GET" && it.path == "/api/items" }) // and no pull over the local edits

        assertEquals(SyncResult.Done, engine.sync())
        assertEquals("Two", items[7])
    }

    @Test
    fun aPortalWhosePlannerIsDownKeepsTheQueueHoweverOftenItIsTried() = runBlocking {
        db.items().insertAll(listOf(entity(7, "Renamed")))
        items[7] = "Real"
        queue(retitle(7, "Renamed"))
        repeat(7) { // more often than a failing op is retried before it is given up on
            failNextWrite = 502
            assertEquals(SyncResult.Failed("planner is not answering"), engine.sync())
            assertEquals(1, db.pendingOps().count())
            assertEquals(0, db.pendingOps().all().single().attempts)
        }
        assertEquals(SyncResult.Done, engine.sync())
        assertEquals("Renamed", items[7])
        assertTrue(db.syncLog().observeRecent().first().isEmpty())
    }

    // ---- users are managed in Burrow

    @Test
    fun aChipLabelIsStillChangedFromThePhone() = runBlocking {
        db.users().upsert(io.github.lopezec007.planner.data.db.UserEntity(1, "Evan", "#4e79a7", "EL", "c"))
        repo.setUserShort(1, "E")
        assertEquals("E", db.users().get(1)!!.short)
        assertEquals(SyncResult.Done, engine.sync())
        val patch = requests.single { it.method == "PATCH" }
        assertEquals("/api/users/1", patch.path)
        assertEquals("""{"short":"E"}""", patch.sent)
    }

    @Test
    fun userOperationsQueuedBy11AreDiscardedAndTheRestStillGoes() = runBlocking {
        // What 1.1 left: a user made up offline (-2) who owns a new item and
        // was assigned an existing one, a rename with a new chip label, a
        // recolouring, a deletion, and an edit of the user that never was.
        db.users().insertAll(
            listOf(
                io.github.lopezec007.planner.data.db.UserEntity(1, "Evan L", "#000000", "E", "c"),
                io.github.lopezec007.planner.data.db.UserEntity(-2, "Amy", "#9aa3ad", "A", "c"),
            ),
        )
        db.items().insertAll(listOf(entity(7, "Real").copy(assigneeId = -2), entity(-5, "Amy's task").copy(ownerId = -2)))
        items[7] = "Real"
        val queued = listOf(
            """{"kind":"create_user","localId":-2,"body":{"name":"Amy","short":"A"}}""",
            """{"kind":"create_item","localId":-5,"body":{"type":"task","title":"Amy's task","parent_id":1,"owner_id":-2}}""",
            """{"kind":"patch_item","id":7,"body":{"assignee_id":-2}}""",
            """{"kind":"patch_item","id":7,"body":{"title":"Retitled","assignee_id":-2}}""",
            """{"kind":"patch_user","id":1,"body":{"name":"Evan L","short":"E"}}""",
            """{"kind":"patch_user","id":1,"body":{"color":"#000000"}}""",
            """{"kind":"patch_user","id":-2,"body":{"short":"AM"}}""",
            """{"kind":"delete_user","id":4}""",
        )
        for (payload in queued) queueRaw(payload)

        assertEquals(SyncResult.Done, engine.sync()) // in one cycle: nothing is retried, nothing is left
        assertEquals(0, db.pendingOps().count())

        // The server was never asked to add, rename, recolour or delete a user.
        assertEquals(0, requests.count { it.path == "/api/users" && it.method == "POST" })
        assertEquals(0, requests.count { it.method == "DELETE" })
        val userPatches = requests.filter { it.method == "PATCH" && it.path!!.startsWith("/api/users/") }
        assertEquals(listOf("/api/users/1"), userPatches.map { it.path })
        assertEquals("""{"short":"E"}""", userPatches.single().sent) // the chip label alone still went

        // The item was created, without the owner that will never exist; the
        // edits went without the assignee, and the one that was nothing else was not sent.
        val created = requests.single { it.path == "/api/items" && it.method == "POST" }
        assertEquals("""{"type":"task","title":"Amy's task","parent_id":1}""", created.sent)
        val itemPatches = requests.filter { it.method == "PATCH" && it.path == "/api/items/7" }
        assertEquals(listOf("""{"title":"Retitled"}"""), itemPatches.map { it.sent })
        assertEquals("Retitled", items[7])
        assertTrue(items.containsValue("Amy's task"))

        // Every discarded change is in the sync log, with the reason.
        val log = db.syncLog().observeRecent().first()
        assertEquals(5, log.size)
        assertTrue(log.all { it.detail == "users are managed in Burrow now" && it.summary.startsWith("Not applied: ") })
        assertEquals(1, log.count { it.summary.contains("create user") })
        assertEquals(1, log.count { it.summary.contains("delete user 4") })
        assertEquals(1, log.count { it.summary.contains("edit user -2") })
        assertEquals(2, log.count { it.summary.contains("edit user 1") })

        // The pull then left only what the server has.
        assertEquals(listOf("Evan"), db.users().all().map { it.name })
        assertNull(db.users().get(-2))
        assertNull(engine.state.value.lastError)
    }

    @Test
    fun aDiscardedUserIsGoneLocallyAtOnce() = runBlocking {
        // Offline right after the discard would otherwise show an owner that is nobody.
        db.users().insertAll(listOf(io.github.lopezec007.planner.data.db.UserEntity(-2, "Amy", "#9aa3ad", "A", "c")))
        db.items().insertAll(listOf(entity(7, "Real").copy(ownerId = -2, assigneeId = -2)))
        items[7] = "Real"
        queueRaw("""{"kind":"create_user","localId":-2,"body":{"name":"Amy"}}""")
        queue(retitle(7, "x"))
        failNextWrite = 502 // the cycle stops after the user op, before any pull
        assertTrue(engine.sync() is SyncResult.Failed)
        assertNull(db.users().get(-2))
        val item = db.items().get(7)!!
        assertNull(item.ownerId)
        assertNull(item.assigneeId)
        assertEquals(1, db.pendingOps().count())
    }
}
