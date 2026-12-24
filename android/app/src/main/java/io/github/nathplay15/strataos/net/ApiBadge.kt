package io.github.nathplay15.strataos.net

import kotlinx.serialization.Serializable

/** One thing to look at on the NAS (kind: storage, backup, update), in the phone's language. */
@Serializable data class BadgeProblem(val kind: String = "", val message: String = "")

/**
 * The NAS in a few values (NAS 0.21): free space of the data volumes, the RAID state
 * (ok, rebuilding, degraded, failed, none; "" for members) and the last successful backup.
 */
@Serializable data class BadgeSummary(
    val free: Long = 0, val total: Long = 0, val raid: String = "", val lastBackup: String? = null, val backups: Int = 0,
)

/**
 * The app icon badge of the NAS (GET /api/me/badge): the number of things to look at, the same as
 * the status of the NAS ("2 things to look at"); enabled is the account's own setting on the NAS.
 */
@Serializable data class Badge(
    val enabled: Boolean = true, val count: Int = 0, val level: String = "ok",
    val problems: List<BadgeProblem> = emptyList(), val summary: BadgeSummary? = null,
)

fun Api.badge(): Badge = call(get("/api/me/badge"), Badge.serializer())
