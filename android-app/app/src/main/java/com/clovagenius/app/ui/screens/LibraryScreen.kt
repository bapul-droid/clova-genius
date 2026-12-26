package com.clovagenius.app.ui.screens

import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import com.clovagenius.app.model.YouTubeSearchItem
import com.clovagenius.app.ui.ClovaController
import com.clovagenius.app.ui.theme.ClovaIcons

@Composable
fun LibraryScreen(ctrl: ClovaController) {
    var subTab by remember { mutableIntStateOf(0) }
    val tabs = listOf("YouTube", "Radio", "Playlist", "Favorit")

    if (ctrl.activeDevice == null) {
        Box(Modifier.fillMaxSize().padding(24.dp), contentAlignment = Alignment.Center) {
            Text("Hubungkan perangkat Clova di tab Perangkat terlebih dahulu.", color = MaterialTheme.colorScheme.onSurfaceVariant)
        }
        return
    }

    Column(Modifier.fillMaxSize()) {
        PrimaryTabRow(selectedTabIndex = subTab) {
            tabs.forEachIndexed { i, title ->
                Tab(selected = subTab == i, onClick = { subTab = i }, text = { Text(title, maxLines = 1) })
            }
        }
        when (subTab) {
            0 -> YouTubeSearchTab(ctrl)
            1 -> RadioCatalogTab(ctrl)
            2 -> PlaylistsTab(ctrl)
            3 -> FavoritesHistoryTab(ctrl)
        }
    }
}

@Composable
private fun YouTubeSearchTab(ctrl: ClovaController) {
    var query by remember { mutableStateOf("") }
    var playlistPickerItem by remember { mutableStateOf<YouTubeSearchItem?>(null) }
    var newPlaylistName by remember { mutableStateOf("") }

    Column(Modifier.fillMaxSize().padding(horizontal = 16.dp, vertical = 12.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
        Row(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalAlignment = Alignment.CenterVertically) {
            OutlinedTextField(
                value = query,
                onValueChange = { query = it },
                label = { Text("Cari lagu YouTube (standalone)") },
                singleLine = true,
                modifier = Modifier.weight(1f)
            )
            Button(onClick = { ctrl.searchYouTube(query) }, enabled = !ctrl.isSearchingYT && query.isNotBlank()) {
                Icon(ClovaIcons.Search, contentDescription = null, modifier = Modifier.size(18.dp))
                Spacer(Modifier.width(4.dp))
                Text(if (ctrl.isSearchingYT) "..." else "Cari")
            }
        }

        LazyColumn(verticalArrangement = Arrangement.spacedBy(8.dp)) {
            items(ctrl.ytSearchResults, key = { it.videoId }) { item ->
                Card(shape = RoundedCornerShape(14.dp)) {
                    Column(Modifier.padding(12.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                        Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
                            Column(Modifier.weight(1f)) {
                                Text(item.title, style = MaterialTheme.typography.bodyMedium, fontWeight = FontWeight.SemiBold, maxLines = 2, overflow = TextOverflow.Ellipsis)
                                Text("${item.channel} • ${item.durationText.ifBlank { "${item.durationSec}s" }}", style = MaterialTheme.typography.labelSmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
                            }
                            FilledIconButton(onClick = { ctrl.playYouTubeItem(item) }, enabled = !ctrl.isBusy) {
                                Icon(ClovaIcons.Play, contentDescription = "Putar")
                            }
                        }
                        Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                            AssistChip(onClick = { ctrl.enqueueYouTubeItem(item, playNext = false) }, label = { Text("+ Antrean") })
                            AssistChip(onClick = { playlistPickerItem = item }, label = { Text("+ Playlist") })
                            AssistChip(onClick = { ctrl.addYouTubeFavorite(item) }, label = { Text("Favorit") })
                        }
                    }
                }
            }
        }
    }

    playlistPickerItem?.let { ytItem ->
        AlertDialog(
            onDismissRequest = { playlistPickerItem = null },
            title = { Text("Simpan ke Playlist") },
            text = {
                Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    Text(ytItem.title, style = MaterialTheme.typography.bodySmall, maxLines = 2)
                    ctrl.playlists.forEach { pl ->
                        FilledTonalButton(
                            onClick = {
                                ctrl.addYouTubeToPlaylist(pl.name, ytItem)
                                playlistPickerItem = null
                            },
                            modifier = Modifier.fillMaxWidth()
                        ) {
                            Text("${pl.name} (${pl.items.size} lagu)")
                        }
                    }
                    OutlinedTextField(
                        value = newPlaylistName,
                        onValueChange = { newPlaylistName = it },
                        label = { Text("Atau buat playlist baru") },
                        singleLine = true,
                        modifier = Modifier.fillMaxWidth()
                    )
                }
            },
            confirmButton = {
                if (newPlaylistName.isNotBlank()) {
                    Button(onClick = {
                        ctrl.addYouTubeToPlaylist(newPlaylistName.trim(), ytItem)
                        newPlaylistName = ""
                        playlistPickerItem = null
                    }) { Text("Buat & Simpan") }
                }
            },
            dismissButton = { TextButton(onClick = { playlistPickerItem = null }) { Text("Tutup") } }
        )
    }
}

@Composable
private fun RadioCatalogTab(ctrl: ClovaController) {
    var filter by remember { mutableStateOf("") }
    val filtered = remember(ctrl.radioStations, filter) {
        if (filter.isBlank()) ctrl.radioStations
        else ctrl.radioStations.filter {
            it.name.contains(filter, true) || it.city.contains(filter, true) || it.genre.contains(filter, true)
        }
    }
    Column(Modifier.fillMaxSize().padding(horizontal = 16.dp, vertical = 12.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
        OutlinedTextField(
            value = filter,
            onValueChange = { filter = it },
            label = { Text("Filter ${ctrl.radioStations.size} Radio Indonesia (iRadio, Prambors...)") },
            singleLine = true,
            modifier = Modifier.fillMaxWidth()
        )
        LazyColumn(verticalArrangement = Arrangement.spacedBy(8.dp)) {
            items(filtered, key = { it.id }) { st ->
                val isFav = ctrl.favorites.any { it.stationId == st.id }
                Card(shape = RoundedCornerShape(14.dp), modifier = Modifier.fillMaxWidth().clickable { ctrl.playRadioStation(st) }) {
                    Row(Modifier.padding(12.dp), verticalAlignment = Alignment.CenterVertically) {
                        Column(Modifier.weight(1f)) {
                            Text(st.name, style = MaterialTheme.typography.bodyMedium, fontWeight = FontWeight.SemiBold)
                            Text("${st.city} • ${st.genre}", style = MaterialTheme.typography.labelSmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
                        }
                        IconButton(onClick = {
                            if (isFav) ctrl.removeFavorite("radio:${st.id}") else ctrl.addRadioFavorite(st)
                        }) {
                            Icon(
                                if (isFav) ClovaIcons.HeartFilled else ClovaIcons.HeartOutline,
                                contentDescription = "Favorit",
                                tint = if (isFav) MaterialTheme.colorScheme.error else MaterialTheme.colorScheme.onSurfaceVariant
                            )
                        }
                        FilledTonalIconButton(onClick = { ctrl.playRadioStation(st) }) {
                            Icon(ClovaIcons.Play, contentDescription = "Putar")
                        }
                    }
                }
            }
        }
    }
}

@Composable
private fun PlaylistsTab(ctrl: ClovaController) {
    var newName by remember { mutableStateOf("") }
    var expandedId by remember { mutableStateOf<String?>(null) }

    LazyColumn(
        modifier = Modifier.fillMaxSize().padding(horizontal = 16.dp),
        verticalArrangement = Arrangement.spacedBy(10.dp),
        contentPadding = PaddingValues(vertical = 12.dp)
    ) {
        item {
            Row(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalAlignment = Alignment.CenterVertically) {
                OutlinedTextField(
                    value = newName,
                    onValueChange = { newName = it },
                    label = { Text("Nama playlist lokal baru") },
                    singleLine = true,
                    modifier = Modifier.weight(1f)
                )
                Button(onClick = { ctrl.createPlaylist(newName); newName = "" }, enabled = newName.isNotBlank()) {
                    Icon(ClovaIcons.Add, contentDescription = null, modifier = Modifier.size(18.dp))
                    Spacer(Modifier.width(4.dp))
                    Text("Buat")
                }
            }
        }

        if (ctrl.playlists.isEmpty()) {
            item {
                Card(shape = RoundedCornerShape(14.dp), colors = CardDefaults.cardColors(containerColor = MaterialTheme.colorScheme.surfaceVariant)) {
                    Text(
                        "Belum ada playlist lokal. Buat playlist lalu tambahkan lagu dari pencarian YouTube (metadata saja, resolusi URL on-demand).",
                        modifier = Modifier.padding(16.dp),
                        style = MaterialTheme.typography.bodySmall,
                        color = MaterialTheme.colorScheme.onSurfaceVariant
                    )
                }
            }
        } else {
            items(ctrl.playlists, key = { it.id }) { pl ->
                val expanded = expandedId == pl.id
                Card(shape = RoundedCornerShape(14.dp)) {
                    Column(Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                        Row(
                            Modifier.fillMaxWidth().clickable { expandedId = if (expanded) null else pl.id },
                            verticalAlignment = Alignment.CenterVertically
                        ) {
                            Column(Modifier.weight(1f)) {
                                Text(pl.name, style = MaterialTheme.typography.titleSmall, fontWeight = FontWeight.SemiBold)
                                Text("${pl.items.size} lagu • Resolusi YouTube on-demand", style = MaterialTheme.typography.labelSmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
                            }
                            FilledTonalIconButton(onClick = { ctrl.playPlaylist(pl.id, shuffle = false) }, enabled = pl.items.isNotEmpty() && !ctrl.isBusy) {
                                Icon(ClovaIcons.Play, contentDescription = "Putar")
                            }
                            IconButton(onClick = { ctrl.deletePlaylist(pl.id) }) {
                                Icon(ClovaIcons.Delete, contentDescription = "Hapus", tint = MaterialTheme.colorScheme.error)
                            }
                        }
                        Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                            AssistChip(onClick = { ctrl.playPlaylist(pl.id, shuffle = true) }, label = { Text("Putar Acak") }, enabled = pl.items.isNotEmpty())
                            AssistChip(onClick = { ctrl.addCurrentToPlaylist(pl.name) }, label = { Text("+ Lagu Aktif") }, enabled = ctrl.status.nowPlaying.title.isNotBlank())
                        }
                        if (expanded && pl.items.isNotEmpty()) {
                            HorizontalDivider(color = MaterialTheme.colorScheme.outline.copy(alpha = 0.25f))
                            pl.items.forEachIndexed { idx, item ->
                                Row(Modifier.fillMaxWidth().padding(vertical = 4.dp), verticalAlignment = Alignment.CenterVertically) {
                                    Text("${idx + 1}. ${item.title}", modifier = Modifier.weight(1f), style = MaterialTheme.typography.bodySmall, maxLines = 1, overflow = TextOverflow.Ellipsis)
                                    IconButton(onClick = { ctrl.removePlaylistItem(pl.id, idx) }, modifier = Modifier.size(30.dp)) {
                                        Icon(ClovaIcons.Delete, contentDescription = "Hapus item", modifier = Modifier.size(16.dp))
                                    }
                                }
                            }
                        }
                    }
                }
            }
        }
    }
}

@Composable
private fun FavoritesHistoryTab(ctrl: ClovaController) {
    LazyColumn(
        modifier = Modifier.fillMaxSize().padding(horizontal = 16.dp),
        verticalArrangement = Arrangement.spacedBy(10.dp),
        contentPadding = PaddingValues(vertical = 12.dp)
    ) {
        item {
            Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween, verticalAlignment = Alignment.CenterVertically) {
                Text("Favorit (${ctrl.favorites.size})", style = MaterialTheme.typography.titleSmall, fontWeight = FontWeight.SemiBold)
                if (ctrl.favorites.isNotEmpty()) {
                    FilledTonalButton(onClick = { ctrl.playFavorites("all") }) {
                        Text("Putar Semua")
                    }
                }
            }
        }
        items(ctrl.favorites, key = { "fav_${it.id}" }) { fav ->
            Card(shape = RoundedCornerShape(12.dp), modifier = Modifier.fillMaxWidth().clickable { ctrl.playMediaItem(fav) }) {
                Row(Modifier.padding(12.dp), verticalAlignment = Alignment.CenterVertically) {
                    Column(Modifier.weight(1f)) {
                        Text(fav.title, style = MaterialTheme.typography.bodyMedium, fontWeight = FontWeight.Medium, maxLines = 1, overflow = TextOverflow.Ellipsis)
                        Text(if (fav.kind == "radio") "Radio Favorit" else "YouTube Favorit • ${fav.artist}", style = MaterialTheme.typography.labelSmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
                    }
                    IconButton(onClick = { ctrl.removeFavorite(fav.id) }) {
                        Icon(ClovaIcons.Delete, contentDescription = "Hapus", modifier = Modifier.size(18.dp))
                    }
                }
            }
        }

        item {
            Spacer(Modifier.height(6.dp))
            Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween, verticalAlignment = Alignment.CenterVertically) {
                Text("Riwayat Pemutaran (${ctrl.history.size})", style = MaterialTheme.typography.titleSmall, fontWeight = FontWeight.SemiBold)
                if (ctrl.history.isNotEmpty()) {
                    TextButton(onClick = { ctrl.clearHistory() }) { Text("Bersihkan") }
                }
            }
        }
        itemsIndexed(ctrl.history, key = { idx, h -> "hist_${idx}_${h.id}_${h.playedAt}" }) { _, h ->
            Card(shape = RoundedCornerShape(12.dp), modifier = Modifier.fillMaxWidth().clickable { ctrl.playHistoryItem(h) }) {
                Row(Modifier.padding(12.dp), verticalAlignment = Alignment.CenterVertically) {
                    Column(Modifier.weight(1f)) {
                        Text(h.title, style = MaterialTheme.typography.bodyMedium, maxLines = 1, overflow = TextOverflow.Ellipsis)
                        Text("${if (h.kind == "radio") "Radio" else "YouTube"} • ${h.source}", style = MaterialTheme.typography.labelSmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
                    }
                    Icon(ClovaIcons.Play, contentDescription = "Putar ulang", modifier = Modifier.size(20.dp), tint = MaterialTheme.colorScheme.primary)
                }
            }
        }
    }
}
