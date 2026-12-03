StrataOS Android 0.13.3: several AI providers and the ChatGPT sign-in with a code. It works with StrataOS 0.15 NAS (the providers need 0.15.6); installed apps find this update by themselves.

- **Assistant settings** (Manage → Control panel → Assistant): the list of AI providers of the NAS (a local Ollama, API keys, ChatGPT accounts), with the model chosen in the provider's own list, the default one, light mode and thinking.
- **ChatGPT sign-in with a code**: the app shows the code and opens OpenAI's page; the NAS connects once you approve. The other method (sign in in a browser and paste the address) is explained step by step, and the pasted address is checked.
- **Assistant**: when the NAS has several providers, a switch picks the one of the conversation; administrators can also pick the model. A reopened conversation keeps its choice.
- **Errors**: the assistant now shows the provider's own message when it refuses a request (with a NAS on 0.15.6).
- **Films**: when the phone's audio decoder fails (for example after seeking in a film whose sound is MP3), the app tries the phone's next decoder, then asks the NAS for AAC sound and goes on at the same place instead of showing "Playback failed" (the AAC sound needs a NAS on 0.15.6).
- **Plain playback errors**: instead of the player's technical words, the error screen says what failed (the sound, the picture, the connection to the NAS) and what may help; **Details** still shows the technical message.
