// The one ViewModel shared by every screen: the repository snapshot, the
// phone preferences and the sync state as StateFlows, plus the preference
// setters. Screens call the repository directly for data changes.
package io.github.lopezec007.planner.ui

import android.content.Intent
import androidx.lifecycle.ViewModel
import androidx.lifecycle.ViewModelProvider
import androidx.lifecycle.viewModelScope
import io.github.lopezec007.planner.Graph
import io.github.lopezec007.burrow.client.BurrowSession
import io.github.lopezec007.planner.attach.Outbox
import io.github.lopezec007.planner.burrow.BurrowStatus
import io.github.lopezec007.planner.data.model.ColorMode
import io.github.lopezec007.planner.data.model.Criteria
import io.github.lopezec007.planner.data.model.Group
import io.github.lopezec007.planner.data.model.SortLookup
import io.github.lopezec007.planner.data.model.SortSpec
import io.github.lopezec007.planner.data.repo.PlannerRepository
import io.github.lopezec007.planner.data.repo.Snapshot
import io.github.lopezec007.planner.data.sync.SyncPhase
import io.github.lopezec007.planner.data.sync.SyncState
import io.github.lopezec007.planner.prefs.AppPrefs
import io.github.lopezec007.planner.prefs.DotSize
import io.github.lopezec007.planner.prefs.Prefs
import io.github.lopezec007.planner.prefs.View
import io.github.lopezec007.planner.ui.scratch.ScratchEditor
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.SharingStarted
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.combine
import kotlinx.coroutines.flow.stateIn
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext

/**
 * What the List and Timeline show: the groups after search, filters and
 * sort, with the layout they were built for. [flat] travels with the groups
 * because a sorted Flat list comes as runs (the same parent may head several
 * groups, see SortSpec.apply), which a Nested list must never be handed.
 * [grouped]: in Flat, each parent's tasks still sit together. [sort] is the
 * order the groups are in, so the list can go back to its top when it changes.
 */
data class Listing(val groups: List<Group>, val flat: Boolean, val grouped: Boolean, val sort: SortSpec = SortSpec()) {
    companion object {
        val EMPTY = Listing(emptyList(), flat = false, grouped = true)
    }
}

class PlannerViewModel(val graph: Graph) : ViewModel() {
    val repo: PlannerRepository get() = graph.repo
    val outbox: Outbox get() = graph.outbox
    private val prefsStore: Prefs get() = graph.prefs

    val snapshot: StateFlow<Snapshot> = repo.snapshot
        .stateIn(viewModelScope, SharingStarted.WhileSubscribed(5_000), Snapshot.EMPTY)

    /** Null until DataStore has been read once (so Setup is not flashed on a configured app). */
    val prefs: StateFlow<AppPrefs?> = prefsStore.flow
        .stateIn(viewModelScope, SharingStarted.Eagerly, null)

    val sync: StateFlow<SyncState> = repo.syncState

    /** The search text lives here, not in the stored criteria (as in the web UI). */
    val searchText = MutableStateFlow("")

    /** Items created in this session stay visible even when the filters would hide them. */
    private val pinned = MutableStateFlow<Set<Long>>(emptySet())
    fun pin(id: Long) { pinned.value = pinned.value + id }

    /** The groups after search, filters and sort, in display order. */
    val listing: StateFlow<Listing> = combine(snapshot, prefs, searchText, pinned) { snap, p, text, pins ->
        val c = (p?.criteria ?: Criteria()).withClosedDays(snap.settings.closedDays).copy(text = text)
        val flat = p?.flat ?: false
        val sort = p?.sort ?: SortSpec()
        val filtered = c.apply(snap.groups, { snap.itemsById[it] }, pins)
        val lookup = SortLookup(item = { snap.itemsById[it] }, userName = { snap.usersById[it]?.name })
        Listing(sort.apply(filtered, flat, lookup), flat, sort.groupedIn(flat), sort)
    }.stateIn(viewModelScope, SharingStarted.WhileSubscribed(5_000), Listing.EMPTY)

    // ---- preference setters

    fun setView(v: View) = viewModelScope.launch { prefsStore.setView(v) }
    fun setFlat(flat: Boolean) = viewModelScope.launch { prefsStore.setFlat(flat) }
    fun setCriteria(c: Criteria) {
        pinned.value = emptySet()
        viewModelScope.launch { prefsStore.setCriteria(c.copy(text = "")) }
    }
    fun toggleCollapsed(parentId: Long) = viewModelScope.launch {
        val cur = prefsStore.current().collapsed
        prefsStore.setCollapsed(if (parentId in cur) cur - parentId else cur + parentId)
    }
    fun setSort(s: SortSpec) = viewModelScope.launch { prefsStore.setSort(s) }
    fun setMatrixHideClosed(hide: Boolean) = viewModelScope.launch { prefsStore.setMatrixHideClosed(hide) }
    fun setBarColor(m: ColorMode) = viewModelScope.launch { prefsStore.setBarColor(m) }
    fun setPointColor(m: ColorMode) = viewModelScope.launch { prefsStore.setPointColor(m) }
    fun setDotSize(s: DotSize) = viewModelScope.launch { prefsStore.setDotSize(s) }
    fun setAccount(id: Long?) = viewModelScope.launch { prefsStore.setAccount(id) }
    fun setNotify(enabled: Boolean, hour: Int, minute: Int) = viewModelScope.launch { prefsStore.setNotify(enabled, hour, minute) }
    fun setNotifyDays(days: Int) = viewModelScope.launch { prefsStore.setNotifyDays(days) }
    fun setScratchWrap(wrap: Boolean) = viewModelScope.launch { prefsStore.setScratchWrap(wrap) }

    // ---- scratch pads

    /** One editor per pad, kept here so a save still lands after the screen is left. */
    private val scratchEditors = HashMap<String, ScratchEditor>()

    fun scratchEditor(scope: String): ScratchEditor =
        scratchEditors.getOrPut(scope) { ScratchEditor(scope, repo, viewModelScope) }

    /** Saves whatever is typed but not yet saved (on leaving the Scratch screen). */
    fun flushScratch() = viewModelScope.launch { for (e in scratchEditors.values) e.flush() }

    /**
     * Points the app at a server typed in Setup (with its API token, and the
     * account); the app is then no longer connected through Burrow. A
     * changed address drops the local copy and the queue; a changed token
     * alone does not: it is the same server, and what is queued still goes.
     */
    fun setServer(url: String, token: String, accountId: Long?) = viewModelScope.launch {
        val before = prefsStore.current().serverUrl
        if (before.isNotBlank() && before != url) graph.syncEngine.reset()
        prefsStore.setServer(url, token, accountId)
    }

    // ---- Burrow

    /** What the Burrow app last said when it gave no token (signed out, not let in, gone). */
    val burrowStatus: StateFlow<BurrowStatus> get() = graph.burrow.status

    /** Burrow's screen that lets this app in; null when the Burrow app is not installed. */
    fun burrowConnectIntent(): Intent? = graph.burrowApp.connectIntent()

    /**
     * Asks the Burrow app who is signed in and sets the app up with what it
     * gives: the address, the token and the account. Returns Burrow's
     * answer; anything but Ok has changed nothing (when the app was set up
     * by hand before, it still is).
     */
    suspend fun connectBurrow(): BurrowSession {
        val s = withContext(Dispatchers.IO) { graph.burrowApp.session() }
        if (s is BurrowSession.Ok) graph.burrow.take(s)
        return s
    }

    /**
     * Asks the Burrow app again (the app came to the front, or the user was
     * just there). Another token starts a sync by itself (Graph); when
     * Burrow says nothing new and the last sync did not get through, it is
     * tried again now that the app is in front (in the background the
     * system may have kept it off the network).
     */
    fun refreshBurrow() = viewModelScope.launch {
        val before = prefsStore.current()
        if (!before.viaBurrow) return@launch
        graph.burrow.refresh()
        val after = prefsStore.current()
        val same = after.serverUrl == before.serverUrl && after.apiToken == before.apiToken
        val stuck = sync.value.let { it.lastError != null || it.phase == SyncPhase.OFFLINE }
        if (same && stuck) repo.requestSync()
    }

    fun requestSync() = repo.requestSync()

    class Factory(private val graph: Graph) : ViewModelProvider.Factory {
        @Suppress("UNCHECKED_CAST")
        override fun <T : ViewModel> create(modelClass: Class<T>): T = PlannerViewModel(graph) as T
    }
}
