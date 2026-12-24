package io.github.nathplay15.strataos

import io.github.nathplay15.strataos.net.Badge
import io.github.nathplay15.strataos.net.BadgeProblem
import io.github.nathplay15.strataos.net.BadgeSummary
import io.github.nathplay15.strataos.net.json
import io.github.nathplay15.strataos.notify.AppBadge
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class AppBadgeTest {
    private val two = Badge(
        enabled = true, count = 2, level = "warning",
        problems = listOf(BadgeProblem("storage", "Volume data is 91% full"), BadgeProblem("backup", "The backup “Weekly” failed")),
        summary = BadgeSummary(free = 400, total = 1000, raid = "degraded", lastBackup = "2026-12-20T03:00:00Z", backups = 1),
    )

    @Test
    fun decodesTheNasAnswer() {
        val b = json.decodeFromString(Badge.serializer(), """{"enabled":true,"count":1,"level":"error","problems":[{"kind":"storage","message":"x"}],"summary":{"free":5,"total":10,"raid":"ok","backups":0}}""")
        assertEquals(1, b.count)
        assertEquals("ok", b.summary?.raid)
        assertNull(b.summary?.lastBackup)
        // A NAS before 0.21: no level, no summary.
        val old = json.decodeFromString(Badge.serializer(), """{"enabled":true,"count":0,"problems":[]}""")
        assertNull(old.summary)
        assertFalse(AppBadge.shows(old))
    }

    @Test
    fun showsOnlyWhenSomethingNeedsAttention() {
        assertTrue(AppBadge.shows(two))
        assertFalse(AppBadge.shows(two.copy(enabled = false)))
        assertFalse(AppBadge.shows(two.copy(count = 0, problems = emptyList())))
    }

    @Test
    fun signatureIgnoresSmallSpaceMoves() {
        val sig = AppBadge.signature(two)
        assertEquals(sig, AppBadge.signature(two.copy(summary = two.summary!!.copy(free = 404))))
        assertNotEquals(sig, AppBadge.signature(two.copy(summary = two.summary!!.copy(free = 300))))
        assertNotEquals(sig, AppBadge.signature(two.copy(summary = two.summary!!.copy(raid = "ok"))))
        assertNotEquals(sig, AppBadge.signature(two.copy(summary = two.summary!!.copy(lastBackup = "2026-12-21T03:00:00Z"))))
        assertNotEquals(sig, AppBadge.signature(two.copy(count = 1, problems = two.problems.take(1))))
    }

    @Test
    fun repostAfterAChangeOrARestart() {
        assertTrue(AppBadge.repost("b", "a", 2000, 1000))
        assertFalse(AppBadge.repost("a", "a", 2000, 1000)) // swiped away: stays away
        assertTrue(AppBadge.repost("a", "a", 500, 1000)) // posted before the phone restarted
    }

    @Test
    fun raidWords() {
        assertEquals(R.string.badge_raid_ok, AppBadge.raidText("ok"))
        assertEquals(R.string.badge_raid_failed, AppBadge.raidText("failed"))
        assertNull(AppBadge.raidText("none"))
        assertNull(AppBadge.raidText(""))
    }
}
