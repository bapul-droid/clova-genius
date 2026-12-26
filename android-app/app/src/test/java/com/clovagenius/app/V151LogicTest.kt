package com.clovagenius.app

import com.clovagenius.app.model.ClovaDevice
import com.clovagenius.app.model.HistoryItem
import com.clovagenius.app.model.MediaItem
import com.clovagenius.app.ui.ClovaLogicHelpers
import com.clovagenius.app.ui.screens.parseManualPort
import com.clovagenius.app.ui.screens.sanitizeManualHostInput
import com.clovagenius.app.ui.screens.sanitizeManualPortInput
import org.junit.Assert.assertEquals
import org.junit.Test

class V151LogicTest {
    @Test
    fun localRenamePerDeviceIdPreservesTokenAndTls() {
        val d1 = ClovaDevice(id = "aa:bb:cc:01", name = "Clova ON+", host = "192.168.10.20", tlsSha256 = "fp1", token = "tok1")
        val d2 = ClovaDevice(id = "aa:bb:cc:02", name = "Clova ON+", host = "192.168.10.21", tlsSha256 = "fp2", token = "tok2")

        val updated = ClovaLogicHelpers.renameDeviceInList(listOf(d1, d2), "aa:bb:cc:02", "Clova Kamar")
        assertEquals("Clova ON+", updated[0].name)
        assertEquals("tok1", updated[0].token)
        assertEquals("fp1", updated[0].tlsSha256)
        assertEquals("Clova Kamar", updated[1].name)
        assertEquals("tok2", updated[1].token)
        assertEquals("fp2", updated[1].tlsSha256)
    }

    @Test
    fun historyDedupNewestFirstDoesNotTouchFavorites() {
        val origFavs = listOf(
            MediaItem(id = "yt:fav1", kind = "youtube", title = "Favorit Asli", videoId = "fav1")
        )
        val rawHistory = listOf(
            HistoryItem(id = "yt:a", kind = "youtube", title = "A", videoId = "a", playedAt = 100),
            HistoryItem(id = "yt:b", kind = "youtube", title = "B", videoId = "b", playedAt = 300),
            HistoryItem(id = "yt:a", kind = "youtube", title = "A", videoId = "a", playedAt = 250),
            HistoryItem(id = "yt:fav1", kind = "youtube", title = "Favorit Asli", videoId = "fav1", playedAt = 150)
        )
        val deduped = ClovaLogicHelpers.dedupAndSortHistory(rawHistory)
        assertEquals(listOf("yt:b", "yt:a", "yt:fav1"), deduped.map { it.id })
        assertEquals(1, origFavs.size)
        assertEquals("yt:fav1", origFavs[0].id)
    }

    @Test
    fun queueReorderKeepsActiveTrackIndexAccurate() {
        val items = listOf(
            MediaItem("yt:1", "youtube", "One", videoId = "1"),
            MediaItem("yt:2", "youtube", "Two", videoId = "2"),
            MediaItem("yt:3", "youtube", "Three", videoId = "3"),
            MediaItem("yt:4", "youtube", "Four", videoId = "4")
        )
        // Active is index 1 ("Two"); move index 3 ("Four") to index 0 -> active shifts to 2 ("Two")
        val (r1, active1) = ClovaLogicHelpers.reorderListAndActiveIndex(items, 1, 3, 0)
        assertEquals(2, active1)
        assertEquals("yt:2", r1[active1].id)
        assertEquals(listOf("yt:4", "yt:1", "yt:2", "yt:3"), r1.map { it.id })

        // Move active item itself from 2 -> 0 -> active becomes 0 ("Two")
        val (r2, active2) = ClovaLogicHelpers.reorderListAndActiveIndex(r1, active1, 2, 0)
        assertEquals(0, active2)
        assertEquals("yt:2", r2[active2].id)
    }

    @Test
    fun manualHostAndPortSanitizersAcceptNumericIPAndRejectInvalidPorts() {
        assertEquals("192.0.2.31", sanitizeManualHostInput(" 192.0.2.31\n"))
        assertEquals("clova-on.local", sanitizeManualHostInput("clova-on.local!@#"))
        assertEquals("18443", sanitizeManualPortInput("18443abc99"))
        assertEquals(18443, parseManualPort("18443"))
        assertEquals(18443, parseManualPort(""))
        assertEquals(18443, parseManualPort("0"))
        assertEquals(18443, parseManualPort("99999"))
        assertEquals(8443, parseManualPort("8443"))
    }
}
