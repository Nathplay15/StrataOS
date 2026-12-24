package io.github.nathplay15.strataos.net

import kotlinx.serialization.Serializable

// The family chat of the NAS (api/h_chat.go): what the phone needs to tell
// of new messages when no push distributor is installed (the chat itself
// opens in the web interface).

@Serializable data class ChatConversation(
    val id: String = "", val kind: String = "", val title: String = "", val members: List<String> = emptyList(),
    val lastSeq: Long = 0, val lastFrom: String = "", val preview: String = "", val unread: Int = 0, val muted: Boolean = false,
)
@Serializable data class ChatList(val conversations: List<ChatConversation> = emptyList(), val me: String = "", val unread: Int = 0)

fun Api.chatList(): ChatList = call(get("/api/chat"), ChatList.serializer())
