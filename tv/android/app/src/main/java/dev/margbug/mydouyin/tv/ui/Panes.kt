package dev.margbug.mydouyin.tv.ui

import androidx.compose.foundation.ExperimentalFoundationApi
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.lazy.grid.GridCells
import androidx.compose.foundation.lazy.grid.itemsIndexed
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.focus.focusRestorer
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.tv.material3.MaterialTheme
import androidx.tv.material3.Text
import dev.margbug.mydouyin.tv.core.Aspect
import dev.margbug.mydouyin.tv.ui.theme.TvColors

// ------------------------------------------------------------------ history

@OptIn(ExperimentalFoundationApi::class)
@Composable
fun HistoryPane(vm: AppViewModel) {
    Column(Modifier.fillMaxSize().padding(top = 8.dp)) {
        Row(verticalAlignment = Alignment.CenterVertically) {
            Text("继续观看 · 七端同步", style = MaterialTheme.typography.headlineSmall, color = TvColors.text)
            Spacer(Modifier.width(16.dp))
            KeyHint("长按 OK", "删除记录")
        }
        val refresh = vm.historyRefresh
        if (vm.history is Load.Ready && refresh is Load.Failed) {
            PillButton("观看记录刷新失败，重试", vm::refreshHistory)
        }
        when (val h = vm.history) {
            Load.Loading -> StatusMessage("加载中…")
            is Load.Failed -> ErrorPane(vm, h.error, retry = vm::refreshHistory)
            is Load.Ready -> if (h.value.isEmpty()) {
                StatusMessage("还没有观看记录")
            } else {
                Box(Modifier.fillMaxSize()) {
                    TvPivotGrid(
                        columns = GridCells.Fixed(4),
                        modifier = Modifier.fillMaxSize().focusRestorer(),
                        contentPadding = PaddingValues(top = 16.dp, bottom = 120.dp, start = 10.dp, end = 10.dp),
                        horizontalArrangement = Arrangement.spacedBy(16.dp),
                        verticalArrangement = Arrangement.spacedBy(18.dp),
                    ) {
                        itemsIndexed(h.value, key = { i, c -> "${c.source.id}:${c.id}:$i" }) { i, card ->
                            val focusKey = "history/${card.source.id}/${card.id}/$i"
                            MediaCardView(
                                card.copy(badge = card.badge.ifEmpty { vm.modeInfo(card.source).label }),
                                Aspect.LANDSCAPE,
                                width = null,
                                onClick = { vm.openCard(card) },
                                onLongClick = { vm.openCardMenu(card, focusKey, h.value, null) },
                                onFocused = { vm.onCardFocused(card, focusKey, h.value, null) },
                                restoreFocus = vm.restoreFocusKey == focusKey || (i == 0 && vm.restoreFocusKey == FOCUS_FIRST),
                                onRestored = { vm.restoreFocusKey = null },
                            )
                        }
                    }
                }
            }
        }
    }
}

// ------------------------------------------------------------------ shared pane rows

@Composable
internal fun SettingRow(
    label: String,
    value: String,
    valueColor: Color = TvColors.textDim,
    modifier: Modifier = Modifier,
    onClick: () -> Unit,
) {
    var focused by remember { mutableStateOf(false) }
    val labelStyle = MaterialTheme.typography.bodyLarge
    TvSurface(
        onClick = onClick,
        modifier = modifier.fillMaxWidth().heightIn(min = 52.dp),
        shape = RoundedCornerShape(12.dp),
        onFocus = { focused = it },
        focusScale = 1.0f,
    ) {
        Row(
            Modifier.fillMaxWidth().padding(horizontal = 18.dp, vertical = 12.dp),
            horizontalArrangement = Arrangement.spacedBy(12.dp),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            Text(
                label,
                style = if (focused) labelStyle.copy(fontWeight = FontWeight.SemiBold) else labelStyle,
                color = if (focused) TvColors.focusText else TvColors.text,
                maxLines = 1,
                softWrap = false,
                overflow = TextOverflow.Ellipsis,
                modifier = Modifier.weight(1f),
            )
            Text(
                value,
                style = MaterialTheme.typography.bodyMedium,
                color = if (focused) TvColors.focusText else valueColor,
                maxLines = 1,
                softWrap = false,
                overflow = TextOverflow.Ellipsis,
                modifier = Modifier.widthIn(max = 280.dp),
            )
        }
    }
}
