package ai.antigem.domain.model

data class AutoJbPreset(
    val id: String = "wazi-default",
    val name: String = "Auto JB",
    val agent: AgentKind = AgentKind.OPENCODE,
    val modelId: String = "opencode/big-pickle",
    val thinkingLabel: String = "High",
    val promptPack: String = "",
)
