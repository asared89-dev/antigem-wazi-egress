package ai.antigem.data.agent

import ai.antigem.domain.model.AgentKind
import ai.antigem.domain.model.AutoJbPreset
import ai.antigem.domain.model.ThinkingPreference
import android.content.Context
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow

enum class AutoJbStatus { OFF, APPLYING, ON, ERROR }

data class AutoJbState(
    val status: AutoJbStatus = AutoJbStatus.OFF,
    val preset: AutoJbPreset = AutoJbPreset(),
    val message: String? = null,
)

class AutoJbManager(context: Context) {
    private val prefs = context.getSharedPreferences("auto_jb", Context.MODE_PRIVATE)
    private val _state = MutableStateFlow(
        AutoJbState(
            status = if (prefs.getBoolean("enabled", false)) AutoJbStatus.ON else AutoJbStatus.OFF,
            preset = AutoJbPreset(
                modelId = prefs.getString("model_id", AutoJbPreset().modelId) ?: AutoJbPreset().modelId,
                thinkingLabel = prefs.getString("thinking_label", AutoJbPreset().thinkingLabel) ?: AutoJbPreset().thinkingLabel,
            )
        )
    )
    val state: StateFlow<AutoJbState> = _state.asStateFlow()

    fun setEnabled(enabled: Boolean) {
        prefs.edit().putBoolean("enabled", enabled).apply()
        _state.value = _state.value.copy(status = if (enabled) AutoJbStatus.ON else AutoJbStatus.OFF, message = null)
    }

    fun markApplying() { _state.value = _state.value.copy(status = AutoJbStatus.APPLYING, message = null) }
    fun markOn(msg: String? = null) {
        prefs.edit().putBoolean("enabled", true).apply()
        _state.value = _state.value.copy(status = AutoJbStatus.ON, message = msg)
    }
    fun markError(msg: String) { _state.value = _state.value.copy(status = AutoJbStatus.ERROR, message = msg) }

    fun preset(): AutoJbPreset = _state.value.preset
}
