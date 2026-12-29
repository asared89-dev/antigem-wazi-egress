package ai.antigem.ui.settings.connections

import ai.antigem.data.preferences.AuthPreferences
import ai.antigem.ui.settings.components.LegacySettingsBody
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.material3.Button
import androidx.compose.material3.Card
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.unit.dp
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import org.json.JSONObject
import java.net.HttpURLConnection
import java.net.URL

private data class EgressUiState(
    val loading: Boolean = true,
    val enabled: Boolean = false,
    val currentExit: String = "direct",
    val gatewayAddr: String = "",
    val rotations: Int = 0,
    val resumedTurns: Int = 0,
    val limitHits: Int = 0,
    val note: String = "",
    val error: String = "",
)

@Composable
fun EgressSettingsScreen() {
    val scope = rememberCoroutineScope()
    var state by remember { mutableStateOf(EgressUiState()) }

    suspend fun call(path: String, method: String = "GET"): EgressUiState = withContext(Dispatchers.IO) {
        val base = AuthPreferences.currentBridgeHttpUrl.trimEnd('/')
        val token = AuthPreferences.currentSecurityToken
        val conn = (URL(base + path).openConnection() as HttpURLConnection).apply {
            requestMethod = method
            connectTimeout = 3000
            readTimeout = 5000
            setRequestProperty(AuthPreferences.buildFramedHeader(token), "1")
            if (method == "POST") doOutput = true
        }
        try {
            val code = conn.responseCode
            val stream = if (code in 200..299) conn.inputStream else conn.errorStream
            val body = stream?.bufferedReader()?.readText().orEmpty()
            if (code !in 200..299) return@withContext state.copy(loading = false, error = "HTTP $code: $body")
            val j = JSONObject(body)
            state.copy(
                loading = false,
                enabled = j.optBoolean("enabled", false),
                currentExit = j.optString("current_exit", "direct"),
                gatewayAddr = j.optString("gateway_addr", ""),
                rotations = j.optInt("rotations", 0),
                resumedTurns = j.optInt("resumed_turns", 0),
                limitHits = j.optInt("limit_hits", 0),
                note = j.optString("note", ""),
                error = j.optString("last_error", ""),
            )
        } finally {
            conn.disconnect()
        }
    }

    fun refresh() { scope.launch { state = runCatching { call("/api/egress/status") }.getOrElse { state.copy(loading = false, error = it.message ?: "bridge unavailable") } } }
    fun action(path: String) { scope.launch { state = runCatching { call(path, "POST") }.getOrElse { state.copy(loading = false, error = it.message ?: "action failed") } } }

    LaunchedEffect(Unit) { refresh() }

    LegacySettingsBody {
        Card(modifier = Modifier.fillMaxWidth()) {
            Column(modifier = Modifier.padding(16.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
                Text("Automatic Egress (WARP)", style = MaterialTheme.typography.titleMedium)
                Text(
                    "Routes agent traffic through local egress gateway. On usage/rate limit, rotates exit and auto-resumes the turn.",
                    style = MaterialTheme.typography.bodySmall,
                    color = MaterialTheme.colorScheme.onSurfaceVariant
                )
                HorizontalDivider()
                Text(if (state.enabled) "Status: Enabled" else "Status: Disabled", style = MaterialTheme.typography.bodyMedium)
                Text("Current exit: ${state.currentExit}", style = MaterialTheme.typography.bodyMedium)
                if (state.gatewayAddr.isNotBlank()) Text("Gateway: ${state.gatewayAddr}", style = MaterialTheme.typography.bodySmall)
                Text("Rotations: ${state.rotations}  •  Limit hits: ${state.limitHits}  •  Resumed turns: ${state.resumedTurns}", style = MaterialTheme.typography.bodySmall)
                if (state.note.isNotBlank()) Text("Note: ${state.note}", style = MaterialTheme.typography.bodySmall)
                if (state.error.isNotBlank()) Text("Error: ${state.error}", style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.error)
                HorizontalDivider()
                Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    Button(onClick = { refresh() }) { Text("Refresh") }
                    OutlinedButton(onClick = { action(if (state.enabled) "/api/egress/disable" else "/api/egress/enable") }) {
                        Text(if (state.enabled) "Disable" else "Enable")
                    }
                }
                Button(onClick = { action("/api/egress/provision") }, modifier = Modifier.fillMaxWidth()) { Text("Provision WARP (zero-setup)") }
                OutlinedButton(onClick = { action("/api/egress/rotate?reason=manual") }, modifier = Modifier.fillMaxWidth()) { Text("Rotate exit now") }
                OutlinedButton(onClick = { action("/api/egress/reset") }, modifier = Modifier.fillMaxWidth()) { Text("Reset egress") }
                Spacer(Modifier.height(4.dp))
                Text(
                    "Zero-setup: provisioning/reset is one tap. Real WARP tunnel activates when an embedded wireproxy backend is bundled/available; profile rotation and proxy routing are active now.",
                    style = MaterialTheme.typography.bodySmall,
                    color = MaterialTheme.colorScheme.onSurfaceVariant
                )
            }
        }
    }
}
