package com.clovagenius.app.ui.screens

import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.gestures.detectVerticalDragGestures
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.zIndex
import com.clovagenius.app.model.DEFAULT_EQ_PRESETS
import com.clovagenius.app.ui.ClovaController
import com.clovagenius.app.ui.theme.ClovaIcons
import kotlin.math.roundToInt

@Composable
fun NowPlayingScreen(ctrl: ClovaController) {
    val st = ctrl.status
    val np = st.nowPlaying
    val q = st.queue
    val isPlaying = np.state == "playing" || np.state == "ducked"

    if (ctrl.activeDevice == null) {
        Box(Modifier.fillMaxSize().padding(24.dp), contentAlignment = Alignment.Center) {
            Text("Pilih atau pairing perangkat Clova di tab Perangkat terlebih dahulu.", color = MaterialTheme.colorScheme.onSurfaceVariant)
        }
        return
    }

    LazyColumn(
        modifier = Modifier.fillMaxSize().padding(horizontal = 16.dp),
        verticalArrangement = Arrangement.spacedBy(12.dp),
        contentPadding = PaddingValues(vertical = 12.dp)
    ) {
        item {
            Card(
                shape = RoundedCornerShape(22.dp),
                colors = CardDefaults.cardColors(containerColor = MaterialTheme.colorScheme.surface)
            ) {
                Column(Modifier.padding(20.dp), verticalArrangement = Arrangement.spacedBy(14.dp)) {
                    // Acoustic Hero Banner
                    Box(
                        modifier = Modifier
                            .fillMaxWidth()
                            .height(140.dp)
                            .clip(RoundedCornerShape(16.dp))
                            .background(
                                Brush.linearGradient(
                                    listOf(
                                        MaterialTheme.colorScheme.primaryContainer,
                                        MaterialTheme.colorScheme.secondaryContainer
                                    )
                                )
                            )
                            .padding(16.dp)
                    ) {
                        Column(Modifier.align(Alignment.TopStart), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                            val badge = when {
                                st.bluetooth -> "BLUETOOTH A2DP"
                                np.kind == "quran_radio" -> "RADIO AL-QURAN 24 JAM"
                                np.kind == "quran" -> "AL-QURAN STREAMING"
                                np.kind == "radio" -> "RADIO INDONESIA"
                                np.kind == "music" || np.kind == "youtube" -> "YOUTUBE STANDALONE"
                                else -> st.state
                            }
                            Surface(shape = RoundedCornerShape(8.dp), color = MaterialTheme.colorScheme.surface.copy(alpha = 0.8f)) {
                                Text(
                                    badge,
                                    modifier = Modifier.padding(horizontal = 10.dp, vertical = 4.dp),
                                    style = MaterialTheme.typography.labelSmall,
                                    fontWeight = FontWeight.Bold
                                )
                            }
                            if (np.state == "ducked") {
                                Surface(shape = RoundedCornerShape(8.dp), color = MaterialTheme.colorScheme.tertiary.copy(alpha = 0.25f)) {
                                    Text(
                                        "Ducked ${np.duckPercent}% (AI Berbicara)",
                                        modifier = Modifier.padding(horizontal = 10.dp, vertical = 4.dp),
                                        style = MaterialTheme.typography.labelSmall
                                    )
                                }
                            }
                        }

                        Icon(
                            ClovaIcons.MusicNote,
                            contentDescription = null,
                            modifier = Modifier.align(Alignment.BottomEnd).size(56.dp),
                            tint = MaterialTheme.colorScheme.primary.copy(alpha = 0.65f)
                        )

                        Column(Modifier.align(Alignment.BottomStart).padding(end = 64.dp)) {
                            Text(
                                text = np.title.ifBlank { "Tidak ada media diputar" },
                                style = MaterialTheme.typography.titleLarge,
                                fontWeight = FontWeight.Bold,
                                maxLines = 2,
                                overflow = TextOverflow.Ellipsis
                            )
                            val sub = when {
                                np.icyTitle.isNotBlank() && np.icyTitle != np.title -> "Lagu: ${np.icyTitle}"
                                np.artist.isNotBlank() -> np.artist
                                q.source.isNotBlank() -> q.source
                                else -> "Pilih lagu YouTube atau radio di Pustaka"
                            }
                            Text(
                                text = sub,
                                style = MaterialTheme.typography.bodySmall,
                                color = MaterialTheme.colorScheme.onSurfaceVariant,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis
                            )
                        }
                    }

                    // Source, queue position & favorite toggle
                    Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween, verticalAlignment = Alignment.CenterVertically) {
                        Column {
                            val posText = if (q.total > 0) "Antrean ${q.position}/${q.total} • ${q.source}" else "Antrean kosong"
                            Text(posText, style = MaterialTheme.typography.labelMedium, color = MaterialTheme.colorScheme.onSurfaceVariant)
                            if (np.upNextTitle.isNotBlank()) {
                                Text("Berikutnya: ${np.upNextTitle}", style = MaterialTheme.typography.labelSmall, color = MaterialTheme.colorScheme.primary, maxLines = 1, overflow = TextOverflow.Ellipsis)
                            }
                        }
                        IconButton(onClick = { ctrl.toggleCurrentFavorite() }, enabled = np.title.isNotBlank()) {
                            Icon(
                                if (np.isFavorite) ClovaIcons.HeartFilled else ClovaIcons.HeartOutline,
                                contentDescription = "Favorit",
                                tint = if (np.isFavorite) MaterialTheme.colorScheme.error else MaterialTheme.colorScheme.onSurfaceVariant
                            )
                        }
                    }

                    // Primary Transport Controls
                    Row(
                        Modifier.fillMaxWidth(),
                        horizontalArrangement = Arrangement.SpaceEvenly,
                        verticalAlignment = Alignment.CenterVertically
                    ) {
                        FilledTonalIconButton(onClick = { ctrl.prevTrack() }, enabled = !ctrl.isBusy && q.total > 0) {
                            Icon(ClovaIcons.SkipPrev, contentDescription = "Sebelumnya")
                        }
                        FilledIconButton(
                            onClick = { ctrl.togglePlayPause() },
                            modifier = Modifier.size(64.dp).clip(CircleShape)
                        ) {
                            Icon(
                                if (isPlaying) ClovaIcons.Pause else ClovaIcons.Play,
                                contentDescription = if (isPlaying) "Jeda" else "Putar",
                                modifier = Modifier.size(32.dp)
                            )
                        }
                        FilledTonalIconButton(onClick = { ctrl.stopMedia() }) {
                            Icon(ClovaIcons.Stop, contentDescription = "Stop")
                        }
                        FilledTonalIconButton(onClick = { ctrl.nextTrack() }, enabled = !ctrl.isBusy && (q.hasNext || q.total > 1)) {
                            Icon(ClovaIcons.SkipNext, contentDescription = "Berikutnya")
                        }
                    }

                    // Shuffle & Repeat row
                    Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        FilterChip(
                            selected = q.shuffle,
                            onClick = { ctrl.toggleShuffle() },
                            label = { Text(if (q.shuffle) "Acak: ON" else "Acak: OFF", maxLines = 1, softWrap = false) }
                        )
                        FilterChip(
                            selected = q.repeat != "off",
                            onClick = { ctrl.cycleRepeat() },
                            label = {
                                Text(
                                    when (q.repeat) {
                                        "one" -> "Ulang: Satu"
                                        "all" -> "Ulang: Semua"
                                        else -> "Ulang: OFF"
                                    },
                                    maxLines = 1,
                                    softWrap = false
                                )
                            }
                        )
                    }

                    // Dedicated single-line Volume & EQ strip (always readable on 1 line)
                    val eqLabel = DEFAULT_EQ_PRESETS.firstOrNull { it.id == st.eq.preset }?.name
                        ?: st.eq.preset.replaceFirstChar { it.uppercase() }
                    Surface(
                        shape = RoundedCornerShape(12.dp),
                        color = MaterialTheme.colorScheme.surfaceVariant,
                        modifier = Modifier.fillMaxWidth()
                    ) {
                        Row(
                            modifier = Modifier.fillMaxWidth().padding(horizontal = 12.dp, vertical = 8.dp),
                            horizontalArrangement = Arrangement.SpaceBetween,
                            verticalAlignment = Alignment.CenterVertically
                        ) {
                            Text(
                                text = "Volume ${st.volume}%",
                                style = MaterialTheme.typography.labelMedium,
                                fontWeight = FontWeight.SemiBold,
                                maxLines = 1,
                                softWrap = false
                            )
                            Text(
                                text = "EQ: $eqLabel",
                                style = MaterialTheme.typography.labelMedium,
                                fontWeight = FontWeight.SemiBold,
                                color = MaterialTheme.colorScheme.primary,
                                maxLines = 1,
                                softWrap = false,
                                overflow = TextOverflow.Ellipsis
                            )
                        }
                    }
                }
            }
        }

        // Playback Queue Section (supports drag-and-drop reorder without interrupting active track)
        item {
            Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween, verticalAlignment = Alignment.CenterVertically) {
                Column {
                    Text("Antrean Pemutaran (${q.items.size})", style = MaterialTheme.typography.titleSmall, fontWeight = FontWeight.SemiBold)
                    if (q.items.size > 1) {
                        Text("Geser ikon ≡ untuk ubah urutan tanpa memutus lagu aktif", style = MaterialTheme.typography.labelSmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
                    }
                }
                if (q.items.isNotEmpty()) {
                    TextButton(onClick = { ctrl.clearQueue() }) { Text("Bersihkan") }
                }
            }
        }

        if (q.items.isEmpty()) {
            item {
                Card(shape = RoundedCornerShape(14.dp), colors = CardDefaults.cardColors(containerColor = MaterialTheme.colorScheme.surfaceVariant)) {
                    Text(
                        "Antrean kosong. Putar playlist, favorit, atau tambahkan lagu YouTube dari tab Pustaka.",
                        modifier = Modifier.padding(16.dp),
                        style = MaterialTheme.typography.bodySmall,
                        color = MaterialTheme.colorScheme.onSurfaceVariant
                    )
                }
            }
        } else {
            itemsIndexed(q.items, key = { idx, it -> "${idx}_${it.id}" }) { idx, item ->
                val active = idx == q.index
                var dragging by remember(q.items.size) { mutableStateOf(false) }
                var dragOffsetY by remember(q.items.size) { mutableFloatStateOf(0f) }
                val rowHeightPx = with(LocalDensity.current) { 70.dp.toPx() }

                Card(
                    shape = RoundedCornerShape(12.dp),
                    colors = CardDefaults.cardColors(
                        containerColor = if (active) MaterialTheme.colorScheme.primaryContainer.copy(alpha = 0.45f) else MaterialTheme.colorScheme.surface
                    ),
                    modifier = Modifier
                        .fillMaxWidth()
                        .zIndex(if (dragging) 5f else 0f)
                        .graphicsLayer {
                            translationY = dragOffsetY
                            shadowElevation = if (dragging) 12f else 0f
                        }
                        .clickable { ctrl.jumpQueue(idx) }
                ) {
                    Row(Modifier.padding(horizontal = 10.dp, vertical = 10.dp), verticalAlignment = Alignment.CenterVertically) {
                        Icon(
                            ClovaIcons.DragHandle,
                            contentDescription = "Geser urutan",
                            tint = MaterialTheme.colorScheme.onSurfaceVariant,
                            modifier = Modifier
                                .size(30.dp)
                                .padding(4.dp)
                                .pointerInput(idx, q.items.size) {
                                    detectVerticalDragGestures(
                                        onDragStart = {
                                            dragging = true
                                            dragOffsetY = 0f
                                        },
                                        onVerticalDrag = { change, dragAmount ->
                                            change.consume()
                                            dragOffsetY += dragAmount
                                        },
                                        onDragCancel = {
                                            dragging = false
                                            dragOffsetY = 0f
                                        },
                                        onDragEnd = {
                                            val deltaSteps = (dragOffsetY / rowHeightPx).roundToInt()
                                            val target = (idx + deltaSteps).coerceIn(0, q.items.lastIndex)
                                            dragging = false
                                            dragOffsetY = 0f
                                            if (target != idx) {
                                                ctrl.reorderQueue(idx, target)
                                            }
                                        }
                                    )
                                }
                        )
                        Text(
                            "${idx + 1}",
                            style = MaterialTheme.typography.labelLarge,
                            fontWeight = FontWeight.Bold,
                            color = if (active) MaterialTheme.colorScheme.primary else MaterialTheme.colorScheme.onSurfaceVariant,
                            modifier = Modifier.width(24.dp)
                        )
                        Column(Modifier.weight(1f)) {
                            Text(item.title, style = MaterialTheme.typography.bodyMedium, fontWeight = if (active) FontWeight.Bold else FontWeight.Medium, maxLines = 1, overflow = TextOverflow.Ellipsis)
                            Text(
                                (if (item.kind == "radio") "Radio" else "YouTube") + if (item.artist.isNotBlank()) " • ${item.artist}" else "",
                                style = MaterialTheme.typography.labelSmall,
                                color = MaterialTheme.colorScheme.onSurfaceVariant,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis
                            )
                        }
                        IconButton(onClick = { ctrl.removeQueueIndex(idx) }) {
                            Icon(ClovaIcons.Delete, contentDescription = "Hapus", modifier = Modifier.size(18.dp))
                        }
                    }
                }
            }
        }
    }
}
