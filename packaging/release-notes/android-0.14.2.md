StrataOS Android 0.14.2: pairing now verifies the certificate hostname before trusting it.

- **Safer pairing**: when you pair the app with your NAS, a certificate issued by a public authority is only trusted automatically if it actually matches the NAS hostname. Previously, any publicly trusted certificate was pinned silently, so a network attacker with a valid certificate for a different name could have been trusted without a warning. Certificates that do not match now go through the explicit fingerprint confirmation, as self-signed ones already did.

Installed apps find this update by themselves. It works with StrataOS 0.18.5 and earlier 0.18.x releases.
