package io.github.nathplay15.strataos

import android.webkit.PermissionRequest
import io.github.nathplay15.strataos.net.ChatConversation
import io.github.nathplay15.strataos.notify.ChatNotify
import io.github.nathplay15.strataos.ui.web.micAllowed
import okhttp3.HttpUrl.Companion.toHttpUrl
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class ChatNotifyTest {
    @Test fun webPath() {
        assertEquals("/chat", ChatNotify.webPath("/chat"))
        assertEquals("/chat?c=family", ChatNotify.webPath("/chat?c=family"))
        assertEquals("/chat?c=0a1b2c3d4e5f6a7b8c", ChatNotify.webPath("/chat?c=0a1b2c3d4e5f6a7b8c"))
        // Anything else that could come in an intent is refused.
        assertNull(ChatNotify.webPath("/settings"))
        assertNull(ChatNotify.webPath("https://evil.example/chat"))
        assertNull(ChatNotify.webPath("//evil.example/chat"))
        assertNull(ChatNotify.webPath("/chat?c=x&next=/settings"))
        assertNull(ChatNotify.webPath("/chat?c=../../api"))
        assertNull(ChatNotify.webPath(""))
    }

    @Test fun toNotify() {
        val convs = listOf(
            ChatConversation(id = "family", kind = "family", lastSeq = 10, unread = 2),
            ChatConversation(id = "a", kind = "group", title = "Cousins", lastSeq = 5, unread = 1, muted = true),
            ChatConversation(id = "b", kind = "direct", members = listOf("alice", "bob"), lastSeq = 7, unread = 1),
            ChatConversation(id = "c", kind = "group", lastSeq = 3, unread = 0),
        )
        // Muted and read conversations are never told; told ones only again with newer messages.
        assertEquals(listOf("family", "b"), ChatNotify.toNotify(convs, emptyMap()).map { it.id })
        assertEquals(listOf("b"), ChatNotify.toNotify(convs, mapOf("family" to 10L)).map { it.id })
        assertEquals(listOf("family"), ChatNotify.toNotify(convs, mapOf("family" to 9L, "b" to 7L)).map { it.id })
    }

    @Test fun names() {
        assertEquals("Famille", ChatNotify.name(ChatConversation(kind = "family"), "alice", "Famille"))
        assertEquals("bob", ChatNotify.name(ChatConversation(kind = "direct", members = listOf("alice", "bob")), "alice", "F"))
        assertEquals("Cousins", ChatNotify.name(ChatConversation(kind = "group", title = "Cousins"), "alice", "F"))
    }

    @Test fun microphoneOnlyForTheNas() {
        val base = "https://nas.local:7443".toHttpUrl()
        val audio = arrayOf(PermissionRequest.RESOURCE_AUDIO_CAPTURE)
        assertTrue(micAllowed("https://nas.local:7443/", audio, base))
        assertFalse(micAllowed("https://nas.local:8096/", audio, base)) // an app on another port
        assertFalse(micAllowed("https://evil.example/", audio, base))
        assertFalse(micAllowed("http://nas.local:7443/", audio, base))
        assertFalse(micAllowed(null, audio, base))
        assertFalse(micAllowed("https://nas.local:7443/", arrayOf(PermissionRequest.RESOURCE_VIDEO_CAPTURE), base))
        assertFalse(micAllowed("https://nas.local:7443/", audio + PermissionRequest.RESOURCE_VIDEO_CAPTURE, base))
        assertFalse(micAllowed("https://nas.local:7443/", emptyArray(), base))
    }
}
