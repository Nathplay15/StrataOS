StrataOS desktop app 0.18.3: security and reliability fixes; the app finds this update by itself.

- **Security**: the windows that show pages of the NAS can no longer call the app's own commands, and files on demand ignore names that would lead outside the synced folder.
- **Components updated**: the library the app uses to talk to the system's message bus (D-Bus, on Linux) fixes a case where a service could stop answering.
- **Stopping or restarting the sync** could hang, for example when quitting the app or changing a setting; fixed.
- **Files on demand**: a file you have just saved is no longer replaced by a late answer of the NAS.
- **Experimental features**: the Android apps card is hidden while the NAS keeps its experimental features off (StrataOS 0.27).

Works with StrataOS 0.18.x and later, like 0.18.1.
