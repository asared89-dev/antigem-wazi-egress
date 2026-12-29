package ai.antigem.ui.chat

import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.unit.dp
import ai.antigem.data.agent.AutoJbStatus

@Composable
fun AutoJbPill(
    status: AutoJbStatus,
    onClick: () -> Unit,
    modifier: Modifier = Modifier,
) {
    val bg = when (status) {
        AutoJbStatus.ON -> Color(0xFF2E7D32).copy(alpha = 0.18f)
        AutoJbStatus.APPLYING -> Color(0xFFF9A825).copy(alpha = 0.18f)
        AutoJbStatus.ERROR -> Color(0xFFC62828).copy(alpha = 0.18f)
        AutoJbStatus.OFF -> MaterialTheme.colorScheme.surfaceVariant.copy(alpha = 0.6f)
    }
    val fg = when (status) {
        AutoJbStatus.ON -> Color(0xFF7EE081)
        AutoJbStatus.APPLYING -> Color(0xFFFFD54F)
        AutoJbStatus.ERROR -> Color(0xFFFF8A80)
        AutoJbStatus.OFF -> MaterialTheme.colorScheme.onSurfaceVariant
    }
    val label = when (status) {
        AutoJbStatus.ON -> "Auto JB: ON"
        AutoJbStatus.APPLYING -> "Auto JB..."
        AutoJbStatus.ERROR -> "Auto JB: ERR"
        AutoJbStatus.OFF -> "Auto JB"
    }
    Row(
        modifier = modifier
            .clip(RoundedCornerShape(999.dp))
            .background(bg)
            .clickable(onClick = onClick)
            .padding(horizontal = 10.dp, vertical = 6.dp),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(6.dp)
    ) {
        Text(text = label, color = fg, style = MaterialTheme.typography.labelMedium)
    }
}
