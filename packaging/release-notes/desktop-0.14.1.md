StrataOS desktop app 0.14.1: the Cinema page works again with every NAS. The app finds this update by itself.

- **Cinema**: the page stopped with an error ("undefined is not an object…") when the NAS knew where you had stopped a film. The app read the saved positions under names the NAS does not use; it now reads them as the NAS sends them (`at`, `dur`, `upd`), and a position with a missing or unexpected field is simply sorted last instead of breaking the page. **Continue watching** shows the right progress and time left again.
