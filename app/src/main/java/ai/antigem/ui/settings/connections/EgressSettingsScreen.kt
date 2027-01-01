package ai.antigem.ui.settings.connections

import ai.antigem.data.preferences.AuthPreferences
import ai.antigem.ui.settings.components.LegacySettingsBody
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.Button
import androidx.compose.material3.Card
import androidx.compose.material3.CardDefaults
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.Switch
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import org.json.JSONObject
import java.net.HttpURLConnection
import java.net.URL

private data class EgressProfileUi(val id: String, val name: String, val type: String, val note: String)

private data class EgressUiState(
    val loading: Boolean = true,
    val enabled: Boolean = false,
    val autoRotate: Boolean = true,
    val currentExit: String = "direct",
    val currentProfileId: String = "direct",
    val gatewayAddr: String = "",
    val rotations: Int = 0,
    val resumedTurns: Int = 0,
    val limitHits: Int = 0,
    val note: String = "",
    val error: String = "",
    val profiles: List<EgressProfileUi> = emptyList(),
)

@Composable
fun EgressSettingsScreen() {
    val scope = rememberCoroutineScope()
    var state by remember { mutableStateOf(EgressUiState()) }

    suspend fun call(path: String, method: String = "GET"): String = withContext(Dispatchers.IO) {
        val base = AuthPreferences.currentBridgeHttpUrl.trimEnd('/')
        val token = AuthPreferences.currentSecurityToken
        val conn = (URL(base + path).openConnection() as HttpURLConnection).apply {
            requestMethod = method
            connectTimeout = 3000
            readTimeout = 8000
            setRequestProperty(AuthPreferences.buildFramedHeader(token), "1")
            if (method == "POST") doOutput = true
        }
        try {
            val code = conn.responseCode
            val stream = if (code in 200..299) conn.inputStream else conn.errorStream
            val body = stream?.bufferedReader()?.readText().orEmpty()
            if (code !in 200..299) error("HTTP $code: $body")
            body
        } finally {
            conn.disconnect()
        }
    }

    fun parseStatus(body: String, prev: EgressUiState): EgressUiState {
        val j = JSONObject(body)
        return prev.copy(
            loading = false,
            enabled = j.optBoolean("enabled", false),
            autoRotate = j.optBoolean("auto_rotate", true),
            currentExit = j.optString("current_exit", "direct"),
            currentProfileId = j.optString("current_profile_id", "direct"),
            gatewayAddr = j.optString("gateway_addr", ""),
            rotations = j.optInt("rotations", 0),
            resumedTurns = j.optInt("resumed_turns", 0),
            limitHits = j.optInt("limit_hits", 0),
            note = j.optString("note", ""),
            error = j.optString("last_error", ""),
        )
    }

    fun parseProfiles(body: String): List<EgressProfileUi> {
        val arr = JSONObject(body).optJSONArray("profiles") ?: return emptyList()
        return buildList {
            for (i in 0 until arr.length()) {
                val p = arr.optJSONObject(i) ?: continue
                add(EgressProfileUi(
                    id = p.optString("id"),
                    name = p.optString("name"),
                    type = p.optString("type"),
                    note = p.optString("note"),
                ))
            }
        }
    }

    fun refresh() {
        scope.launch {
            state = runCatching {
                val s = parseStatus(call("/api/egress/status"), state)
                val p = runCatching { parseProfiles(call("/api/egress/profiles")) }.getOrDefault(s.profiles)
                s.copy(profiles = p, error = s.error)
            }.getOrElse { state.copy(loading = false, error = it.message ?: "bridge unavailable") }
        }
    }

    fun action(path: String) {
        scope.launch {
            state = runCatching {
                val s = parseStatus(call(path, "POST"), state)
                val p = runCatching { parseProfiles(call("/api/egress/profiles")) }.getOrDefault(state.profiles)
                s.copy(profiles = p)
            }.getOrElse { state.copy(loading = false, error = it.message ?: "action failed") }
        }
    }

    LaunchedEffect(Unit) { refresh() }

    val activeLabel = when {
        !state.enabled -> "ROUTING OFF"
        else -> "ROUTING ACTIVE"
    }
    val activeColor = if (state.enabled) Color(0xFF7CFF9B) else MaterialTheme.colorScheme.onSurfaceVariant
    val cardShape = RoundedCornerShape(18.dp)

    LegacySettingsBody {
        Column(
            modifier = Modifier.verticalScroll(rememberScrollState()),
            verticalArrangement = Arrangement.spacedBy(14.dp)
        ) {
            Row(modifier = Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween, verticalAlignment = Alignment.CenterVertically) {
                Text("Egress router", style = MaterialTheme.typography.headlineSmall, fontWeight = FontWeight.SemiBold)
                OutlinedButton(onClick = { refresh() }) { Text("Refresh") }
            }
            Text(
                "Automatic routing keeps free usage alive by promoting a verified exit without restarting your chat.",
                style = MaterialTheme.typography.bodyMedium,
                color = MaterialTheme.colorScheme.onSurfaceVariant
            )

            Card(
                modifier = Modifier.fillMaxWidth(),
                shape = cardShape,
                colors = CardDefaults.cardColors(containerColor = MaterialTheme.colorScheme.surfaceVariant.copy(alpha = 0.35f))
            ) {
                Column(modifier = Modifier.padding(16.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    Row(modifier = Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween, verticalAlignment = Alignment.CenterVertically) {
                        Row(verticalAlignment = Alignment.CenterVertically) {
                            Box(modifier = Modifier.size(8.dp).clip(CircleShape).background(activeColor))
                            Spacer(Modifier.width(8.dp))
                            Text(activeLabel, color = activeColor, style = MaterialTheme.typography.labelLarge, fontWeight = FontWeight.SemiBold)
                        }
                        Text(
                            state.currentExit.ifBlank { "Direct" },
                            style = MaterialTheme.typography.bodyMedium,
                            color = MaterialTheme.colorScheme.onSurfaceVariant,
                            modifier = Modifier.padding(start = 12.dp),
                            maxLines = 1
                        )
                    }
                    Text(
                        when {
                            state.currentProfileId.startsWith("masque-") -> "WARP MASQUE"
                            state.currentProfileId.startsWith("warp-") || state.currentExit.contains("WARP", ignoreCase = true) -> "WARP"
                            state.currentProfileId == "direct" || state.currentProfileId.isBlank() -> "Direct"
                            else -> state.currentExit.ifBlank { "Direct" }
                        },
                        style = MaterialTheme.typography.headlineMedium,
                        fontWeight = FontWeight.SemiBold
                    )
                    val endpoint = state.currentExit
                        .replace("WARP MASQUE ", "")
                        .replace("WARP ", "")
                        .trim()
                        .takeIf { it.contains(".") && (state.currentProfileId.startsWith("warp") || state.currentProfileId.startsWith("masque")) }
                    if (endpoint != null) {
                        Text(endpoint, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
                    }
                    Text(
                        "Local gateway: ${if (state.gatewayAddr.isNotBlank()) "http://${state.gatewayAddr}" else "not running"}",
                        style = MaterialTheme.typography.bodyMedium,
                        color = MaterialTheme.colorScheme.onSurfaceVariant
                    )
                }
            }

            Card(modifier = Modifier.fillMaxWidth(), shape = cardShape, colors = CardDefaults.cardColors(containerColor = MaterialTheme.colorScheme.surfaceVariant.copy(alpha = 0.22f))) {
                Column {
                    ToggleRow(
                        title = "Egress routing",
                        subtitle = "Route the engine through one verified local gateway",
                        checked = state.enabled,
                        onChecked = { action(if (it) "/api/egress/enable" else "/api/egress/disable") }
                    )
                    HorizontalDivider(color = MaterialTheme.colorScheme.outlineVariant.copy(alpha = 0.4f))
                    ToggleRow(
                        title = "Auto-rotate on usage limit",
                        subtitle = "Detect a free-limit hit and switch to a working exit automatically",
                        checked = state.autoRotate,
                        onChecked = { action("/api/egress/auto_rotate?enabled=${if (it) "1" else "0"}") }
                    )
                }
            }

            Text("Exit ladder", style = MaterialTheme.typography.titleMedium, color = MaterialTheme.colorScheme.onSurfaceVariant)
            Card(modifier = Modifier.fillMaxWidth(), shape = cardShape, colors = CardDefaults.cardColors(containerColor = MaterialTheme.colorScheme.surfaceVariant.copy(alpha = 0.22f))) {
                Column {
                    ExitRow(
                        title = "WARP built-in (WireGuard)",
                        subtitle = if (state.currentProfileId.startsWith("warp-")) "Active · embedded wireproxy tunnel" else "Bundled · fresh WireGuard identities",
                        selected = state.currentProfileId.startsWith("warp-"),
                        onClick = { action("/api/egress/provision") }
                    )
                    HorizontalDivider(color = MaterialTheme.colorScheme.outlineVariant.copy(alpha = 0.4f))
                    ExitRow(
                        title = "WARP built-in (MASQUE)",
                        subtitle = if (state.currentProfileId.startsWith("masque-")) "Active · embedded MASQUE tunnel" else "Bundled · fresh MASQUE identities (usque)",
                        selected = state.currentProfileId.startsWith("masque-"),
                        onClick = { action("/api/egress/provision?mode=masque") }
                    )
                    HorizontalDivider(color = MaterialTheme.colorScheme.outlineVariant.copy(alpha = 0.4f))
                    ExitRow(
                        title = "Cloudflare WARP (local proxy)",
                        subtitle = "Uses local WARP app/proxy if detected",
                        selected = state.currentProfileId.startsWith("warp-local") || state.currentProfileId.startsWith("env-"),
                        onClick = {
                            val local = state.profiles.firstOrNull { it.id.startsWith("warp-local") || it.id.startsWith("env-") }
                            if (local != null) action("/api/egress/select?id=${local.id}") else refresh()
                        }
                    )
                    HorizontalDivider(color = MaterialTheme.colorScheme.outlineVariant.copy(alpha = 0.4f))
                    ExitRow(
                        title = "Direct",
                        subtitle = "Checked first before rotating",
                        selected = state.currentProfileId == "direct" || state.currentProfileId.isBlank(),
                        onClick = { action("/api/egress/select?id=direct") }
                    )
                }
            }

            if (state.note.isNotBlank()) Text("Note: ${state.note}", style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
            if (state.error.isNotBlank()) Text("Error: ${state.error}", style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.error)
            Text(
                "Rotations: ${state.rotations}  ·  Limit hits: ${state.limitHits}  ·  Resumed turns: ${state.resumedTurns}",
                style = MaterialTheme.typography.bodySmall,
                color = MaterialTheme.colorScheme.onSurfaceVariant
            )

            Row(modifier = Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(10.dp)) {
                OutlinedButton(onClick = { action("/api/egress/reset") }, modifier = Modifier.weight(1f)) { Text("Reset Usage") }
                Button(onClick = { action("/api/egress/rotate?reason=manual") }, modifier = Modifier.weight(1f)) { Text("Rotate exit now") }
            }
        }
    }
}

@Composable
private fun ToggleRow(title: String, subtitle: String, checked: Boolean, onChecked: (Boolean) -> Unit) {
    Row(
        modifier = Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 14.dp),
        verticalAlignment = Alignment.CenterVertically
    ) {
        Column(modifier = Modifier.weight(1f)) {
            Text(title, style = MaterialTheme.typography.titleMedium)
            Spacer(Modifier.height(4.dp))
            Text(subtitle, style = MaterialTheme.typography.bodyMedium, color = MaterialTheme.colorScheme.onSurfaceVariant)
        }
        Switch(checked = checked, onCheckedChange = onChecked)
    }
}

@Composable
private fun ExitRow(title: String, subtitle: String, selected: Boolean, enabled: Boolean = true, onClick: () -> Unit) {
    val border = if (selected) Color(0xFF2E6B4F) else Color.Transparent
    val bg = if (selected) Color(0xFF143228).copy(alpha = 0.35f) else Color.Transparent
    val dot = if (selected) Color(0xFF7CFF9B) else MaterialTheme.colorScheme.onSurfaceVariant.copy(alpha = 0.5f)
    Row(
        modifier = Modifier
            .fillMaxWidth()
            .background(bg)
            .border(width = if (selected) 1.dp else 0.dp, color = border)
            .clickable(enabled = enabled, onClick = onClick)
            .padding(horizontal = 16.dp, vertical = 14.dp),
        verticalAlignment = Alignment.CenterVertically
    ) {
        Box(
            modifier = Modifier.size(18.dp).clip(CircleShape).border(2.dp, dot, CircleShape),
            contentAlignment = Alignment.Center
        ) {
            if (selected) Box(modifier = Modifier.size(8.dp).clip(CircleShape).background(dot))
        }
        Spacer(Modifier.width(12.dp))
        Column(modifier = Modifier.weight(1f)) {
            Text(title, style = MaterialTheme.typography.titleMedium, color = if (enabled) MaterialTheme.colorScheme.onSurface else MaterialTheme.colorScheme.onSurfaceVariant)
            Spacer(Modifier.height(2.dp))
            Text(subtitle, style = MaterialTheme.typography.bodyMedium, color = MaterialTheme.colorScheme.onSurfaceVariant)
        }
    }
}
