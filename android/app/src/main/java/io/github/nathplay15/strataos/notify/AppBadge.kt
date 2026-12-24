package io.github.nathplay15.strataos.notify

import android.content.Context
import android.text.format.DateUtils
import androidx.core.app.NotificationCompat
import androidx.core.app.NotificationManagerCompat
import io.github.nathplay15.strataos.Graph
import io.github.nathplay15.strataos.R
import io.github.nathplay15.strataos.net.ApiException
import io.github.nathplay15.strataos.net.Badge
import io.github.nathplay15.strataos.net.BadgeSummary
import io.github.nathplay15.strataos.net.badge
import io.github.nathplay15.strataos.ui.formatBytes
import java.time.OffsetDateTime

/**
 * The app icon badge (NAS 0.21): Android launchers put a dot (or a number, depending on the
 * launcher) on the icon of an app that has a notification. When something on the NAS needs
 * attention, a quiet notification of the "NAS status" channel carries the number of things to
 * look at (the same as the NAS status), the free space, the RAID state and the last backup; a
 * long-press on the icon shows it. Nothing to look at, or the badge turned off on the NAS: no
 * notification, no dot. Refreshed with the NAS events (every 15 minutes, on a push message) and
 * when the app comes to the front.
 */
object AppBadge {
    private const val TAG = "badge"
    private const val ID = 3

    /** Whether the badge shows: something to look at and the account's setting on. */
    fun shows(b: Badge): Boolean = b.enabled && b.count > 0

    /**
     * What makes the notification new: the problems and the summary, the free space to 1 % of
     * the total (it moves all the time). An unchanged badge is not posted again, so a
     * notification swiped away stays away until something changes (or the phone restarts, which
     * clears the notifications: see [repost]).
     */
    fun signature(b: Badge): String {
        val s = b.summary
        val free = if (s != null && s.total > 0) s.free * 100 / s.total else -1
        return listOf(b.count.toString(), b.level, b.problems.joinToString("|") { it.kind + ":" + it.message }, s?.raid ?: "", s?.lastBackup ?: "", free.toString()).joinToString("\u0000")
    }

    /** Whether to post: a new badge, or the same one posted before the phone last started. */
    fun repost(sig: String, shown: String, shownAt: Long, bootAt: Long): Boolean = sig != shown || shownAt < bootAt

    /** The string of a RAID state (none and members: no word). */
    fun raidText(raid: String): Int? = when (raid) {
        "ok" -> R.string.badge_raid_ok
        "rebuilding" -> R.string.badge_raid_rebuilding
        "degraded" -> R.string.badge_raid_degraded
        "failed" -> R.string.badge_raid_failed
        else -> null
    }

    /** The NAS in one line: "1.2 TB free · RAID OK · Last backup 3 hours ago". */
    fun summaryLine(ctx: Context, s: BadgeSummary?, now: Long = System.currentTimeMillis()): String {
        if (s == null) return ""
        val parts = mutableListOf<String>()
        if (s.total > 0) parts += ctx.getString(R.string.badge_free, formatBytes(s.free))
        raidText(s.raid)?.let { parts += ctx.getString(it) }
        if (s.raid.isNotEmpty()) {
            val at = s.lastBackup?.let { runCatching { OffsetDateTime.parse(it).toInstant().toEpochMilli() }.getOrNull() }
            parts += if (at != null) {
                ctx.getString(R.string.badge_last_backup, DateUtils.getRelativeTimeSpanString(at, now, DateUtils.MINUTE_IN_MILLIS).toString())
            } else {
                ctx.getString(R.string.badge_no_backup)
            }
        }
        return parts.joinToString(" · ")
    }

    /** Reads the badge of the NAS and shows or clears the notification (call off the main thread). */
    fun refresh(ctx: Context) {
        val api = Graph.api() ?: return clear(ctx)
        val b = try {
            api.badge()
        } catch (e: ApiException) {
            // A NAS before 0.16.1 refuses the badge to the app: no badge.
            if (e.status == 403 || e.status == 404 || e.status == 405) clear(ctx)
            return
        }
        apply(ctx, b)
    }

    @Synchronized
    fun apply(ctx: Context, b: Badge) {
        if (!shows(b)) return clear(ctx)
        val sig = signature(b)
        val bootAt = System.currentTimeMillis() - android.os.SystemClock.elapsedRealtime()
        if (!repost(sig, Graph.prefs.badgeShown, Graph.prefs.badgeShownAt, bootAt)) return
        if (!Notifier.canPost(ctx)) return
        val title = ctx.resources.getQuantityString(R.plurals.badge_things, b.count, b.count)
        val line = summaryLine(ctx, b.summary)
        val big = (b.problems.map { "• " + it.message } + listOfNotNull(line.ifEmpty { null })).joinToString("\n")
        val host = Graph.prefs.server?.hostname ?: ""
        val n = NotificationCompat.Builder(ctx, Notifier.STATUS)
            .setSmallIcon(R.drawable.ic_notification)
            .setContentTitle(if (host.isNotEmpty()) "$title · $host" else title)
            .setContentText(line.ifEmpty { b.problems.firstOrNull()?.message ?: "" })
            .setStyle(NotificationCompat.BigTextStyle().bigText(big))
            .setNumber(b.count)
            .setBadgeIconType(NotificationCompat.BADGE_ICON_SMALL)
            .setCategory(NotificationCompat.CATEGORY_STATUS)
            .setPriority(NotificationCompat.PRIORITY_LOW)
            .setOnlyAlertOnce(true)
            .setSilent(true)
            .setContentIntent(Notifier.openApp(ctx, "status"))
            .build()
        @Suppress("MissingPermission")
        NotificationManagerCompat.from(ctx).notify(TAG, ID, n)
        Graph.prefs.badgeShown = sig
        Graph.prefs.badgeShownAt = System.currentTimeMillis()
    }

    /** No badge: removes the notification (and its dot). */
    fun clear(ctx: Context) {
        NotificationManagerCompat.from(ctx).cancel(TAG, ID)
        Graph.prefs.badgeShown = ""
    }
}
