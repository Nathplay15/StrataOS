StrataOS Android 0.15.2: Chat messages as phone notifications, voice messages, and the state of the NAS on the app icon.

- **Chat notifications**: new messages of the NAS's Chat arrive as phone notifications in their own "Chat messages" category, and a tap opens the conversation. They come through your push app (such as ntfy); without one, the app checks every 15 minutes. Muted conversations stay silent. A push app that does not encrypt only gets "New message", without the author or the text.
- **Voice messages**: record them in Chat from the app. The phone asks for the microphone permission the first time.
- **App icon badge**: a dot (or a number, depending on your launcher) on the app icon when something on the NAS needs attention, the same count as the Overview's "things to look at". Long-press the icon for a quiet "NAS status" notification with those things, the free space, the RAID state and the last backup. Turn it off with the app's "NAS status (app icon)" notifications in the phone settings.

Installed apps find this update by themselves. It works with StrataOS 0.18.x, 0.19.x and 0.20.x; the three features above need StrataOS 0.21. Chat notifications need this version: older apps do not get them.
