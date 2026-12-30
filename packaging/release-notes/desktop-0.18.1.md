StrataOS desktop app 0.18.1: a security update of its components; the app finds this update by itself.

- **Components updated**: the library the app uses to talk to the system's message bus (D-Bus, on Linux) is up to date. It fixes a flaw where a message carrying an unknown header could cut the app off from D-Bus (the app uses it on Linux for its notifications, to open files and folders, and to keep a single window open).

Nothing else changes; works with StrataOS 0.18.x and later, like 0.18.0.
