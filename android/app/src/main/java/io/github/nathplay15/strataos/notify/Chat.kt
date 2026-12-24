package io.github.nathplay15.strataos.notify

import android.content.Context
import io.github.nathplay15.strataos.Graph
import io.github.nathplay15.strataos.net.ApiException
import io.github.nathplay15.strataos.net.ChatConversation
import io.github.nathplay15.strataos.net.chatList

/**
 * New messages of the family chat. With a push distributor the NAS pushes
 * them (kind "chat", only for conversations the user did not mute) and
 * [Notifier.chatMessage] shows them; without one, [poll] looks at the
 * unread conversations when the NAS events are checked (every 15 minutes).
 * A tap opens the conversation in the web interface of the app.
 */
object ChatNotify {
    /** The page of the web interface a chat notification opens: /chat, or one
     * conversation (anything else is refused: the extra comes in an intent). */
    fun webPath(link: String): String? {
        if (link == "/chat") return link
        val m = Regex("^/chat\\?c=([A-Za-z0-9_-]{1,64})$").matchEntire(link) ?: return null
        return "/chat?c=" + m.groupValues[1]
    }

    /** Conversations to tell about: unread, not muted, with messages newer
     * than those already told ([told]: conversation → last message number). */
    fun toNotify(convs: List<ChatConversation>, told: Map<String, Long>): List<ChatConversation> =
        convs.filter { it.unread > 0 && !it.muted && it.lastSeq > (told[it.id] ?: 0L) }

    /** The name of a conversation as the user sees it. */
    fun name(c: ChatConversation, me: String, family: String): String = when (c.kind) {
        "family" -> family
        "direct" -> c.members.firstOrNull { it != me } ?: me
        else -> c.title.ifEmpty { family }
    }

    /** Without a push distributor: notifies the conversations with new unread messages. */
    fun poll(ctx: Context) {
        if (Graph.prefs.pushEndpoint.isNotEmpty()) return // the NAS pushes them
        val api = Graph.api() ?: return
        val list = try {
            api.chatList()
        } catch (e: ApiException) {
            if (e.status == 403 || e.status == 404) return // the chat is off, or an older NAS
            throw e
        }
        val told = Graph.prefs.chatTold
        val host = Graph.prefs.server?.hostname ?: ""
        val family = ctx.getString(io.github.nathplay15.strataos.R.string.chat_family)
        toNotify(list.conversations, told).forEach { c ->
            val text = ctx.resources.getQuantityString(io.github.nathplay15.strataos.R.plurals.chat_unread, c.unread, c.unread)
            Notifier.chatMessage(ctx, name(c, list.me, family), text, host, "/chat?c=" + c.id)
        }
        // Read elsewhere: forgotten, so the next message is told again.
        Graph.prefs.chatTold = list.conversations.filter { it.unread > 0 }.associate { it.id to it.lastSeq }
    }
}
