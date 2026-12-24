package io.github.nathplay15.strataos.notify

import android.Manifest
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import androidx.core.app.NotificationCompat
import androidx.core.app.NotificationManagerCompat
import androidx.core.content.ContextCompat
import io.github.nathplay15.strataos.R
import io.github.nathplay15.strataos.ui.MainActivity

object Notifier {
    const val ALERTS = "alerts"
    const val INFO = "info"
    const val BACKUP = "backup"
    const val UPLOADS = "uploads"
    const val SYNC = "sync"
    const val UPDATES = "updates"
    const val CHAT = "chat"
    /** The app icon badge: things to look at on the NAS (AppBadge). */
    const val STATUS = "nas_status"
    const val BACKUP_ID = 1
    const val SIGNED_OUT_ID = 2

    fun createChannels(ctx: Context) {
        val nm = ctx.getSystemService(NotificationManager::class.java)
        nm.createNotificationChannels(listOf(
            NotificationChannel(ALERTS, ctx.getString(R.string.channel_alerts), NotificationManager.IMPORTANCE_HIGH),
            NotificationChannel(INFO, ctx.getString(R.string.channel_info), NotificationManager.IMPORTANCE_DEFAULT),
            NotificationChannel(BACKUP, ctx.getString(R.string.channel_backup), NotificationManager.IMPORTANCE_LOW),
            NotificationChannel(UPLOADS, ctx.getString(R.string.channel_uploads), NotificationManager.IMPORTANCE_LOW),
            NotificationChannel(SYNC, ctx.getString(R.string.sync_title), NotificationManager.IMPORTANCE_LOW),
            NotificationChannel(UPDATES, ctx.getString(R.string.channel_updates), NotificationManager.IMPORTANCE_DEFAULT),
            NotificationChannel(CHAT, ctx.getString(R.string.channel_chat), NotificationManager.IMPORTANCE_HIGH),
            NotificationChannel(STATUS, ctx.getString(R.string.channel_status), NotificationManager.IMPORTANCE_LOW).apply {
                description = ctx.getString(R.string.channel_status_desc)
                setShowBadge(true)
            },
        ))
    }

    fun openApp(ctx: Context, tab: String? = null, section: String? = null): PendingIntent {
        val i = Intent(ctx, MainActivity::class.java).putExtra("tab", tab).addFlags(Intent.FLAG_ACTIVITY_CLEAR_TOP or Intent.FLAG_ACTIVITY_SINGLE_TOP)
        if (section != null) i.putExtra("section", section)
        return PendingIntent.getActivity(
            ctx, (tab + "\u0000" + section).hashCode(), i,
            PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT,
        )
    }

    fun canPost(ctx: Context) = ContextCompat.checkSelfPermission(ctx, Manifest.permission.POST_NOTIFICATIONS) == PackageManager.PERMISSION_GRANTED ||
        android.os.Build.VERSION.SDK_INT < 33

    /** A notification of the NAS (failing disk, failed backup…); its kind picks the screen it opens,
     * and the notification offers to mark it as read without opening the app. */
    fun nasEvent(ctx: Context, id: Long, level: String, subject: String, message: String, host: String, kind: String = "", action: String = "", link: String = "") {
        if (!canPost(ctx)) return
        val (tab, section) = routeOf(kind)
        val n = NotificationCompat.Builder(ctx, if (level == "info") INFO else ALERTS)
            .setSmallIcon(R.drawable.ic_notification)
            .setContentTitle(if (host.isNotEmpty()) "$subject · $host" else subject)
            .setContentText(message)
            .setStyle(NotificationCompat.BigTextStyle().bigText(message))
            .setPriority(if (level == "error") NotificationCompat.PRIORITY_HIGH else NotificationCompat.PRIORITY_DEFAULT)
            .setContentIntent(openApp(ctx, tab, section))
            .addAction(0, ctx.getString(R.string.action_mark_read), EventActionReceiver.markRead(ctx, id))
            .setAutoCancel(true)
            .build()
        @Suppress("MissingPermission")
        NotificationManagerCompat.from(ctx).notify("nas", id.toInt(), n)
    }

    /** Where a tap on a NAS notification lands (the kinds of the NAS notification centre). */
    private fun routeOf(kind: String): Pair<String, String?> = when (kind.lowercase()) {
        "backup" -> "backup" to null
        "storage" -> "manage" to "storage"
        "docker" -> "manage" to "apps"
        "vm" -> "manage" to "vms"
        "surveillance" -> "manage" to "surveillance"
        else -> "status" to null
    }

    /** Opens a page of the web interface in the app (a chat conversation). */
    fun openWeb(ctx: Context, path: String): PendingIntent {
        val i = Intent(ctx, MainActivity::class.java).putExtra("web", path).addFlags(Intent.FLAG_ACTIVITY_CLEAR_TOP or Intent.FLAG_ACTIVITY_SINGLE_TOP)
        return PendingIntent.getActivity(ctx, ("web\u0000" + path).hashCode(), i, PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT)
    }

    /** New messages in a chat conversation: one notification per conversation, replaced by the next one. */
    fun chatMessage(ctx: Context, subject: String, message: String, host: String, link: String) {
        if (!canPost(ctx)) return
        val path = ChatNotify.webPath(link) ?: "/chat"
        val n = NotificationCompat.Builder(ctx, CHAT)
            .setSmallIcon(R.drawable.ic_notification)
            .setContentTitle(subject.ifEmpty { ctx.getString(R.string.chat_title) })
            .setContentText(message)
            .setSubText(host.ifEmpty { null })
            .setStyle(NotificationCompat.BigTextStyle().bigText(message))
            .setCategory(NotificationCompat.CATEGORY_MESSAGE)
            .setPriority(NotificationCompat.PRIORITY_HIGH)
            .setContentIntent(openWeb(ctx, path))
            .setAutoCancel(true)
            .build()
        @Suppress("MissingPermission")
        NotificationManagerCompat.from(ctx).notify("chat", path.hashCode(), n)
    }

    fun signedOut(ctx: Context) {
        if (!canPost(ctx)) return
        val n = NotificationCompat.Builder(ctx, ALERTS)
            .setSmallIcon(R.drawable.ic_notification)
            .setContentTitle(ctx.getString(R.string.signed_out_title))
            .setContentText(ctx.getString(R.string.signed_out_text))
            .setContentIntent(openApp(ctx))
            .setAutoCancel(true)
            .build()
        @Suppress("MissingPermission")
        NotificationManagerCompat.from(ctx).notify(SIGNED_OUT_ID, n)
    }

    fun progress(ctx: Context, channel: String, title: String, text: String, done: Int, total: Int) =
        NotificationCompat.Builder(ctx, channel)
            .setSmallIcon(R.drawable.ic_notification)
            .setContentTitle(title)
            .setContentText(text)
            .setOnlyAlertOnce(true)
            .setOngoing(true)
            .setProgress(total, done, total == 0)
            .setContentIntent(openApp(ctx, "backup"))
            .build()
}
