package io.github.nathplay15.strataos

import io.github.nathplay15.strataos.net.Alert
import io.github.nathplay15.strataos.net.TvApp
import io.github.nathplay15.strataos.net.TvAppsAdmin
import io.github.nathplay15.strataos.net.TvAppsInfo
import io.github.nathplay15.strataos.net.TvNow
import io.github.nathplay15.strataos.net.TvRowEntry
import io.github.nathplay15.strataos.net.entries
import io.github.nathplay15.strataos.net.json
import io.github.nathplay15.strataos.net.manage.NotifySettings
import io.github.nathplay15.strataos.net.moved
import io.github.nathplay15.strataos.net.noteKeys
import io.github.nathplay15.strataos.net.remoteHasVolume
import io.github.nathplay15.strataos.net.tvColor
import io.github.nathplay15.strataos.net.tvFilters
import io.github.nathplay15.strataos.net.tvSections
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class TvLogicTest {
    private fun app(id: String, group: String, other: Boolean = false, kind: String = "web", name: String = id) =
        TvApp(id = id, name = name, group = group, other = other, kind = kind)

    private val catalog = listOf(
        app("netflix", "films", name = "Netflix"),
        app("arte", "channels", name = "Arte"),
        app("bbc", "channels", other = true, name = "BBC iPlayer"),
        app("youtube", "video", name = "YouTube"),
        app("kodi", "native", kind = "native", name = "Kodi"),
        app("vlc", "android", kind = "android", name = "VLC"),
        app("france", "channels", name = "France Télévisions"),
    )

    @Test fun parsesTheUserView() {
        // As /api/tv/apps answers, Go nil slices as null and fields this app does not know.
        val s = """{"row":[{"id":"netflix","name":"Netflix","kind":"web","color":"#e50914","text":"#ffffff","drm":true,"countries":null,
            "inRow":true,"hidden":null,"server":"","local":false,"missing":"","group":"films","notes":["linux"],"gamepad":false,"other":false,"new":1}],
            "catalog":[],"widevine":false,"android":false,"app":"","more":{}}"""
        val v = json.decodeFromString(TvAppsInfo.serializer(), s)
        assertEquals("netflix", v.row.single().id)
        assertTrue(v.row.single().drm)
        assertTrue(v.row.single().countries.isEmpty())
        assertEquals(listOf("linux"), v.row.single().notes)
    }

    @Test fun parsesTheAdminViewOfAnOlderNas() {
        // NAS 0.17.0: no updates, no android block.
        val v = json.decodeFromString(TvAppsAdmin.serializer(), """{"row":[{"id":"arte","hidden":["alice"]}],"catalog":[],"widevine":{"installed":true,"version":"4.10","method":"google"},"arch":"amd64"}""")
        assertNull(v.updates)
        assertFalse(v.android.enabled)
        assertEquals(listOf(TvRowEntry("arte", listOf("alice"), "")), v.entries())
    }

    @Test fun volumeKeysOnlyWhenTheNasSaysWhereTheyGo() {
        assertFalse(remoteHasVolume(null))
        assertFalse(remoteHasVolume(json.decodeFromString(TvNow.serializer(), """{"connected":true,"state":"menu"}""")))
        val now = json.decodeFromString(TvNow.serializer(), """{"connected":true,"state":"menu","now":null,"app":"","volume":"player"}""")
        assertTrue(remoteHasVolume(now))
    }

    @Test fun sectionsFollowTheStoreOrderWithOtherCountriesLast() {
        val s = tvSections(catalog, "", "all", android = false)
        assertEquals(listOf("films", "channels", "video", "native", "other"), s.map { it.key })
        assertEquals(listOf("arte", "france"), s[1].apps.map { it.id })
        assertEquals(listOf("bbc"), s.last().apps.map { it.id })
    }

    @Test fun androidAppsOnlyWhileAndroidIsOn() {
        assertTrue(tvSections(catalog, "", "all", android = true).any { it.key == "android" })
        assertFalse("android" in tvFilters(catalog, android = false))
        assertTrue("android" in tvFilters(catalog, android = true))
    }

    @Test fun searchIgnoresAccentsAndCase() {
        assertEquals(listOf("france"), tvSections(catalog, "TELEVISIONS", "all", false).flatMap { it.apps }.map { it.id })
        assertEquals(listOf("bbc"), tvSections(catalog, "iplayer", "all", false).flatMap { it.apps }.map { it.id })
        assertTrue(tvSections(catalog, "zzz", "all", false).isEmpty())
    }

    @Test fun filtersKeepOneGroupOrOtherCountries() {
        assertEquals(listOf("channels"), tvSections(catalog, "", "channels", false).map { it.key })
        assertEquals(listOf("bbc"), tvSections(catalog, "", "other", false).flatMap { it.apps }.map { it.id })
        assertEquals(listOf("all", "films", "channels", "video", "native", "other"), tvFilters(catalog, false))
    }

    @Test fun movesAnEntryUpAndDownWithinBounds() {
        val l = listOf("a", "b", "c")
        assertEquals(listOf("b", "a", "c"), l.moved(1, -1))
        assertEquals(listOf("a", "c", "b"), l.moved(1, 1))
        assertEquals(l, l.moved(0, -1))
        assertEquals(l, l.moved(2, 1))
        assertEquals(l, l.moved(5, 1))
    }

    @Test fun notesAreHonestAndOnlyWhenTheyApply() {
        assertEquals(listOf("removed", "linux", "geo", "gamepad"),
            TvApp(id = "x", removed = true, notes = listOf("linux", "geo"), countries = listOf("FR"), gamepad = true).noteKeys())
        // A geo note without countries says nothing useful: left out.
        assertEquals(emptyList<String>(), TvApp(id = "x", notes = listOf("geo")).noteKeys())
    }

    @Test fun parsesAppColours() {
        assertEquals(0xFFE50914, tvColor("#e50914", 0))
        assertEquals(7L, tvColor("red", 7))
        assertEquals(7L, tvColor("#12345", 7))
    }

    @Test fun alertsOfOlderAndNewerNas() {
        val old = json.decodeFromString(Alert.serializer(), """{"level":"warn","message":"Disk almost full"}""")
        assertEquals("", old.id)
        val new = json.decodeFromString(Alert.serializer(), """{"level":"warn","message":"Disk almost full","id":"space:/","known":true}""")
        assertEquals("space:/", new.id)
        assertTrue(new.known)
    }

    @Test fun reminderIntervalAbsentOnAnOlderNas() {
        assertNull(json.decodeFromString(NotifySettings.serializer(), "{}").alertRemindDays)
        assertEquals(30, json.decodeFromString(NotifySettings.serializer(), """{"alertRemindDays":30}""").alertRemindDays)
    }
}
