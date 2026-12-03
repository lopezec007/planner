// First-run screen (also reached from Settings > Server > Change…). Two ways
// to say where the planner is and who is asking:
//
//   Connect with Burrow   the Burrow app on this phone gives the address,
//                         the token and the account (whoever is signed in
//                         there). Nothing is typed; the user is asked once,
//                         in Burrow, whether to let Planner in.
//   By hand               the server address, the API token it asks for
//                         (behind the Burrow portal; a 1.x server on the LAN
//                         asks for none), a reachability probe against it,
//                         and the account to use on this phone.
//
// Either way the address is the only host the app ever talks to (README
// "Network policy").
package io.github.lopezec007.planner.ui.setup

import android.app.Activity
import android.content.Intent
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.safeDrawingPadding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.Button
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.RadioButton
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.input.PasswordVisualTransformation
import androidx.compose.ui.text.input.VisualTransformation
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.dp
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import io.github.lopezec007.burrow.client.BurrowSession
import io.github.lopezec007.planner.data.api.ApiException
import io.github.lopezec007.planner.data.api.PlannerApi
import io.github.lopezec007.planner.data.api.UserDto
import io.github.lopezec007.planner.ui.PlannerViewModel
import io.github.lopezec007.planner.ui.components.ColorDot
import io.github.lopezec007.planner.ui.theme.LocalPalette
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import okhttp3.HttpUrl
import java.io.IOException

/** Where the reachability probe stands. */
private sealed class Probe {
    object Idle : Probe()
    object Running : Probe()
    /** No answer at all (no network, tunnel down, wrong host). */
    data class Unreachable(val address: String) : Probe()
    /** Something answered, but not like a planner server. */
    data class Failed(val message: String) : Probe()
    /** The server (the portal in front of it) wants an API token, or another one (401). */
    data class Refused(val hadToken: Boolean) : Probe()
    data class Found(val version: String, val users: List<UserDto>) : Probe()
}

/** Where "Connect with Burrow" stands. */
private sealed class Link {
    object Idle : Link()
    object Asking : Link()
    /** The Burrow app is not on the phone. */
    object NotInstalled : Link()
    /** The user came back from Burrow without having let Planner in. */
    object Declined : Link()
    data class Failed(val message: String) : Link()
}

@Composable
fun SetupScreen(vm: PlannerViewModel, onDone: () -> Unit) {
    val prefs by vm.prefs.collectAsStateWithLifecycle()
    val p = prefs ?: return
    val scope = rememberCoroutineScope()

    // The form starts from what was typed before; what Burrow gave is not
    // something to type (its token is Burrow's to replace).
    var address by remember { mutableStateOf(if (p.viaBurrow) "" else PlannerApi.displayAddress(p.serverUrl, hasToken = p.apiToken.isNotEmpty())) }
    var token by remember { mutableStateOf(if (p.viaBurrow) "" else p.apiToken) }
    var showToken by remember { mutableStateOf(false) }
    var tokenError by remember { mutableStateOf<String?>(null) }
    var parseError by remember { mutableStateOf<String?>(null) }
    var url by remember { mutableStateOf<HttpUrl?>(null) }
    var probe by remember { mutableStateOf<Probe>(Probe.Idle) }
    var accountId by remember { mutableStateOf(if (p.viaBurrow) null else p.accountId) }

    var link by remember { mutableStateOf<Link>(Link.Idle) }
    // By hand is folded away until asked for, unless that is how the app is set up now.
    var byHand by remember { mutableStateOf(p.serverUrl.isNotBlank() && !p.viaBurrow) }

    /**
     * Asks Burrow. When it has nobody signed in, or has not been told to
     * let Planner in, its own screen is opened for that with [open]; null
     * once that has been done: coming back from it without a yes is the
     * user's no.
     */
    fun askBurrow(open: ((Intent) -> Unit)?) {
        link = Link.Asking
        scope.launch {
            link = when (val s = vm.connectBurrow()) {
                is BurrowSession.Ok -> {
                    onDone()
                    Link.Idle
                }
                BurrowSession.NotInstalled -> Link.NotInstalled
                BurrowSession.SignedOut, BurrowSession.NotConnected -> {
                    val intent = if (open != null) vm.burrowConnectIntent() else null
                    if (intent != null && open != null) {
                        open(intent)
                        Link.Asking
                    } else {
                        Link.Declined
                    }
                }
                is BurrowSession.Error -> Link.Failed(s.message)
            }
        }
    }
    // Started for a result: that is how Burrow knows which app is asking.
    val burrowScreen = rememberLauncherForActivityResult(ActivityResultContracts.StartActivityForResult()) { result ->
        if (result.resultCode == Activity.RESULT_OK) askBurrow(null) else link = Link.Declined
    }

    fun connect() {
        val cleanToken = PlannerApi.cleanToken(token)
        if (cleanToken == null) {
            tokenError = "A token has no spaces or line breaks in it"
            return
        }
        tokenError = null
        val parsed = PlannerApi.parseBaseUrl(address, hasToken = cleanToken.isNotEmpty())
        if (parsed == null) {
            parseError = "That does not look like a server address"
            return
        }
        parseError = null
        url = parsed
        token = cleanToken
        probe = Probe.Running
        scope.launch {
            val result = withContext(Dispatchers.IO) {
                try {
                    val api = PlannerApi(parsed, cleanToken)
                    val version = api.probe()
                    val users = api.listUsers()
                    Probe.Found(version.version, users)
                } catch (e: CancellationException) {
                    throw e
                } catch (e: ApiException) {
                    if (e.isUnauthorized) Probe.Refused(cleanToken.isNotEmpty()) else Probe.Failed(e.message ?: "HTTP ${e.code}")
                } catch (e: IOException) {
                    val port = if (parsed.port != HttpUrl.defaultPort(parsed.scheme)) ":${parsed.port}" else ""
                    Probe.Unreachable(parsed.host + port)
                } catch (e: Exception) {
                    Probe.Failed(e.message ?: e.toString())
                }
            }
            probe = result
        }
    }

    fun finish(id: Long?) {
        val u = url ?: return
        vm.setServer(u.toString(), PlannerApi.cleanToken(token).orEmpty(), id)
        onDone()
    }

    Box(
        modifier = Modifier
            .fillMaxSize()
            .safeDrawingPadding()
            .imePadding(),
        contentAlignment = Alignment.Center,
    ) {
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .verticalScroll(rememberScrollState())
                .padding(24.dp),
            horizontalAlignment = Alignment.CenterHorizontally,
        ) {
            Text("Planner", style = MaterialTheme.typography.headlineMedium)
            Spacer(Modifier.height(8.dp))
            Text(
                if (p.viaBurrow) {
                    "Connected through Burrow" + (if (p.burrowUser.isNotBlank()) " as ${p.burrowUser}" else "") +
                        ". Connecting again takes over whoever is signed in there now."
                } else {
                    "The Burrow app on this phone knows where your planner is and who you are. " +
                        "Sign in there once, and there is nothing to type here."
                },
                style = MaterialTheme.typography.bodyMedium,
                textAlign = TextAlign.Center,
            )
            Spacer(Modifier.height(16.dp))
            Button(
                onClick = { askBurrow { burrowScreen.launch(it) } },
                enabled = link != Link.Asking && probe !is Probe.Running,
                modifier = Modifier.fillMaxWidth(),
            ) { Text(if (p.viaBurrow) "Connect with Burrow again" else "Connect with Burrow") }
            when (val l = link) {
                Link.Idle -> {}
                Link.Asking -> {
                    Spacer(Modifier.height(12.dp))
                    Row(verticalAlignment = Alignment.CenterVertically) {
                        CircularProgressIndicator(modifier = Modifier.width(20.dp).height(20.dp), strokeWidth = 2.dp)
                        Spacer(Modifier.width(12.dp))
                        Text("Asking Burrow…", style = MaterialTheme.typography.bodyMedium)
                    }
                }
                else -> {
                    Spacer(Modifier.height(12.dp))
                    Text(
                        when (l) {
                            Link.NotInstalled -> "The Burrow app is not on this phone. Install it and sign in there, or set the server up by hand below."
                            Link.Declined -> "Burrow did not let Planner in. Connect again and choose Allow there, or set the server up by hand below."
                            is Link.Failed -> "Burrow could not say just now: ${l.message}"
                            else -> ""
                        },
                        color = MaterialTheme.colorScheme.error,
                        style = MaterialTheme.typography.bodyMedium,
                        textAlign = TextAlign.Center,
                    )
                }
            }
            Spacer(Modifier.height(20.dp))
            HorizontalDivider()
            if (!byHand) {
                Spacer(Modifier.height(4.dp))
                TextButton(onClick = { byHand = true }) { Text("Set the server up by hand instead") }
                return@Column
            }
            Spacer(Modifier.height(16.dp))
            Text("By hand", style = MaterialTheme.typography.titleMedium)
            Spacer(Modifier.height(8.dp))
            Text(
                "For a planner without the Burrow app: enter the server's address, with its path when it is behind Burrow, " +
                    "and the API token made for it there. Example: https://burrow.example.com/planner",
                style = MaterialTheme.typography.bodyMedium,
                textAlign = TextAlign.Center,
            )
            Spacer(Modifier.height(16.dp))
            OutlinedTextField(
                value = address,
                onValueChange = {
                    address = it
                    parseError = null
                    if (probe !is Probe.Running) probe = Probe.Idle
                },
                label = { Text("Server address") },
                placeholder = { Text("https://host/planner") },
                singleLine = true,
                isError = parseError != null,
                supportingText = {
                    Text(parseError ?: "The app only ever talks to this address.")
                },
                keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Uri, imeAction = ImeAction.Next),
                enabled = probe !is Probe.Running,
                modifier = Modifier.fillMaxWidth(),
            )
            Spacer(Modifier.height(4.dp))
            OutlinedTextField(
                value = token,
                onValueChange = {
                    token = it
                    tokenError = null
                    if (probe !is Probe.Running) probe = Probe.Idle
                },
                label = { Text("API token") },
                singleLine = true,
                isError = tokenError != null,
                supportingText = {
                    Text(
                        tokenError ?: when {
                            // What would be sent in the clear, said before it is.
                            token.isNotBlank() && address.trim().startsWith("http://", ignoreCase = true) ->
                                "With http:// the token is sent unencrypted."
                            else -> "From Burrow's API tokens page, for the app planner. Blank for a server that asks for none."
                        },
                    )
                },
                visualTransformation = if (showToken) VisualTransformation.None else PasswordVisualTransformation(),
                trailingIcon = {
                    TextButton(onClick = { showToken = !showToken }) { Text(if (showToken) "Hide" else "Show") }
                },
                keyboardOptions = KeyboardOptions(
                    keyboardType = KeyboardType.Password,
                    autoCorrectEnabled = false,
                    imeAction = ImeAction.Go,
                ),
                keyboardActions = KeyboardActions(onGo = { connect() }),
                enabled = probe !is Probe.Running,
                modifier = Modifier.fillMaxWidth(),
            )
            Spacer(Modifier.height(12.dp))

            when (val s = probe) {
                Probe.Idle -> {
                    Button(onClick = { connect() }, enabled = address.isNotBlank()) { Text("Connect") }
                }
                Probe.Running -> {
                    Row(verticalAlignment = Alignment.CenterVertically) {
                        CircularProgressIndicator(modifier = Modifier.width(20.dp).height(20.dp), strokeWidth = 2.dp)
                        Spacer(Modifier.width(12.dp))
                        Text("Looking for the server…", style = MaterialTheme.typography.bodyMedium)
                    }
                }
                is Probe.Unreachable -> {
                    Text(
                        "Cannot reach the server at ${s.address} (is the tunnel up?)",
                        color = MaterialTheme.colorScheme.error,
                        style = MaterialTheme.typography.bodyMedium,
                        textAlign = TextAlign.Center,
                    )
                    Spacer(Modifier.height(12.dp))
                    Row(horizontalArrangement = Arrangement.spacedBy(12.dp)) {
                        OutlinedButton(onClick = { connect() }) { Text("Retry") }
                        // Keeps the account when the address did not change (a
                        // reconfiguration while offline); otherwise none.
                        Button(onClick = { finish(if (url?.toString() == p.serverUrl) p.accountId else null) }) {
                            Text("Use anyway")
                        }
                    }
                    Spacer(Modifier.height(8.dp))
                    Text(
                        "Without an account, due-date notifications and the default owner stay off until you pick one in Settings.",
                        style = MaterialTheme.typography.bodySmall,
                        color = LocalPalette.current.subtle,
                        textAlign = TextAlign.Center,
                    )
                }
                is Probe.Refused -> {
                    Text(
                        if (s.hadToken) {
                            "The server refused the API token. Check it against Burrow's API tokens page (it must be " +
                                "one made for the app planner), and that the address ends in the planner's path."
                        } else {
                            "The server asks for an API token. Make one on Burrow's API tokens page for the app " +
                                "planner and enter it above."
                        },
                        color = MaterialTheme.colorScheme.error,
                        style = MaterialTheme.typography.bodyMedium,
                        textAlign = TextAlign.Center,
                    )
                    Spacer(Modifier.height(12.dp))
                    Button(onClick = { connect() }) { Text("Retry") }
                }
                is Probe.Failed -> {
                    Text(
                        "That address does not answer like a planner server: ${s.message}",
                        color = MaterialTheme.colorScheme.error,
                        style = MaterialTheme.typography.bodyMedium,
                        textAlign = TextAlign.Center,
                    )
                    Spacer(Modifier.height(12.dp))
                    Button(onClick = { connect() }) { Text("Retry") }
                }
                is Probe.Found -> {
                    // A stored account that the server no longer lists counts as none.
                    val selected = accountId?.takeIf { id -> s.users.any { it.id == id } }
                    Text(
                        "Planner ${s.version.ifBlank { "?" }} found",
                        style = MaterialTheme.typography.titleMedium,
                        color = MaterialTheme.colorScheme.primary,
                    )
                    Spacer(Modifier.height(16.dp))
                    Text("Who are you?", style = MaterialTheme.typography.titleSmall)
                    Spacer(Modifier.height(4.dp))
                    Text(
                        "The account is what due-date notifications and the default owner use.",
                        style = MaterialTheme.typography.bodySmall,
                        color = LocalPalette.current.subtle,
                        textAlign = TextAlign.Center,
                    )
                    Spacer(Modifier.height(8.dp))
                    Column(Modifier.fillMaxWidth()) {
                        for (u in s.users) {
                            AccountRow(
                                name = u.name,
                                color = u.color,
                                selected = selected == u.id,
                                onClick = { accountId = u.id },
                            )
                        }
                        AccountRow(name = "No account", color = null, selected = selected == null, onClick = { accountId = null })
                    }
                    Spacer(Modifier.height(16.dp))
                    Button(onClick = { finish(selected) }, modifier = Modifier.fillMaxWidth()) { Text("Finish") }
                }
            }
        }
    }
}

@Composable
private fun AccountRow(name: String, color: String?, selected: Boolean, onClick: () -> Unit) {
    Row(
        modifier = Modifier
            .fillMaxWidth()
            .clickable(onClick = onClick)
            .padding(horizontal = 8.dp, vertical = 6.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        RadioButton(selected = selected, onClick = null)
        Spacer(Modifier.width(8.dp))
        if (color != null) {
            ColorDot(color, size = 16)
            Spacer(Modifier.width(8.dp))
        }
        Text(name, style = MaterialTheme.typography.bodyLarge)
    }
}
