package io.github.nathplay15.strataos.net

import io.github.nathplay15.strataos.net.manage.NasJob
import io.github.nathplay15.strataos.net.manage.okSer
import io.github.nathplay15.strataos.net.manage.send
import kotlinx.serialization.Serializable
import java.text.Normalizer

// The TV plugged into the NAS (api/h_hdmi*.go): the HDMI menu and its remote
// (NAS 0.16), the apps of its home screen (0.17), the remote's volume keys
// (0.17.2). An older NAS answers 404: the screens say "update the NAS".

/** GET /api/hdmi/now: what the TV menu does. [volume]: "tv" (HDMI-CEC), "player", "" (NAS older than 0.17.2: no volume keys). */
@Serializable data class TvNowPlaying(val kind: String = "", val title: String = "", val artist: String = "", val album: String = "", val at: Double = 0.0, val duration: Double = 0.0, val paused: Boolean = false)
@Serializable data class TvNow(val connected: Boolean = false, val state: String = "", val now: TvNowPlaying? = null, val app: String = "", val volume: String = "")

/** An app of the TV home screen or of its catalog (tvAppView). */
@Serializable data class TvApp(
    val id: String = "", val name: String = "", val kind: String = "", val color: String = "", val text: String = "", val drm: Boolean = false,
    val countries: List<String> = emptyList(), val inRow: Boolean = false, val hidden: List<String> = emptyList(), val server: String = "",
    val local: Boolean = false, val missing: String = "", val `package`: String = "", val group: String = "", val notes: List<String> = emptyList(),
    val gamepad: Boolean = false, val other: Boolean = false, val removed: Boolean = false, val component: String = "",
)

/** GET /api/tv/apps: the row of this account, the catalog, protected video, the app shown. */
@Serializable data class TvAppsInfo(val row: List<TvApp> = emptyList(), val catalog: List<TvApp> = emptyList(), val widevine: Boolean = false, val android: Boolean = false, val app: String = "")

@Serializable data class Widevine(val installed: Boolean = false, val version: String = "", val method: String = "")
@Serializable data class WidevineCheck(val checked: String = "", val error: String = "")
@Serializable data class TvUpdates(val auto: Boolean = true, val source: String = "", val updated: String = "", val checked: String = "", val error: String = "", val apps: Int = 0, val widevine: WidevineCheck = WidevineCheck())
@Serializable data class WaydroidCheck(val id: String = "", val ok: Boolean = false, val detail: String = "")
@Serializable data class TvAndroid(val enabled: Boolean = false, val checks: List<WaydroidCheck> = emptyList(), val ready: Boolean = false, val hardware: Boolean = false, val refusal: String = "")

/** GET /api/system/hdmi/apps (administrators): the whole row and what it needs. */
@Serializable data class TvAppsAdmin(
    val row: List<TvApp> = emptyList(), val catalog: List<TvApp> = emptyList(), val widevine: Widevine = Widevine(), val arch: String = "",
    val xdotool: Boolean = true, val browser: String = "", val updates: TvUpdates? = null, val android: TvAndroid = TvAndroid(),
)

/** An entry of the row as it is saved. */
@Serializable data class TvRowEntry(val id: String, val hidden: List<String> = emptyList(), val server: String = "")
@Serializable private data class TvRowBody(val row: List<TvRowEntry>)
@Serializable private data class TvAndroidBody(val android: Boolean)
@Serializable private data class TvAutoBody(val autoUpdate: Boolean)
@Serializable private data class TvKey(val key: String)
@Serializable private data class TvId(val id: String)
@Serializable private data class TvPlay(val path: String, val start: Double)
@Serializable data class TvCheck(val updated: Boolean = false, val added: Int = 0, val error: String = "", val apps: Int = 0)

@Serializable data class TvDisplay(val connector: String = "", val mode: String = "")
/** GET /api/system/hdmi (administrators): the HDMI menu settings. */
@Serializable data class HdmiSettings(
    val enabled: Boolean = false, val display: TvDisplay? = null, val installed: Boolean = false, val active: Boolean = false,
    val browser: Boolean = false, val account: String = "", val remote: List<String> = emptyList(),
)
@Serializable private data class HdmiSave(val enabled: Boolean, val account: String, val remote: List<String>)

fun Api.tvNow(): TvNow = call(get("/api/hdmi/now"), TvNow.serializer())
fun Api.tvApps(): TvAppsInfo = call(get("/api/tv/apps"), TvAppsInfo.serializer())
fun Api.tvKey(key: String) { call(request(url("/api/hdmi/remote/key")).post(body(TvKey(key))).build(), okSer) }
fun Api.tvLaunch(id: String) { call(request(url("/api/hdmi/apps/launch")).post(body(TvId(id))).build(), okSer) }
fun Api.tvHome() { call(request(url("/api/hdmi/apps/home")).post(body(emptyMap<String, String>())).build(), okSer) }
fun Api.playOnTv(path: String, start: Double) { call(request(url("/api/hdmi/remote/play")).post(body(TvPlay(path, start))).build(), okSer) }

fun Api.tvAppsAdmin(): TvAppsAdmin = call(get("/api/system/hdmi/apps"), TvAppsAdmin.serializer())
fun Api.saveTvRow(row: List<TvRowEntry>) { call(send("PUT", "/api/system/hdmi/apps", json.encodeToString(TvRowBody.serializer(), TvRowBody(row))), okSer) }
fun Api.setTvAndroid(on: Boolean) { call(send("PUT", "/api/system/hdmi/apps", json.encodeToString(TvAndroidBody.serializer(), TvAndroidBody(on))), okSer) }
fun Api.setTvAutoUpdate(on: Boolean) { call(send("PUT", "/api/system/hdmi/apps", json.encodeToString(TvAutoBody.serializer(), TvAutoBody(on))), okSer) }
fun Api.checkTvApps(): TvCheck = call(send("POST", "/api/tv/apps/check"), TvCheck.serializer())
fun Api.installWidevine(): NasJob = call(send("POST", "/api/system/hdmi/widevine/install"), NasJob.serializer())
fun Api.removeWidevine() { call(send("DELETE", "/api/system/hdmi/widevine"), okSer) }
fun Api.checkWidevine() { call(send("POST", "/api/system/hdmi/widevine/check"), okSer) }
/** Installs a component of the NAS (kodi, retroarch, android, tv): a job. */
fun Api.installComponent(id: String): NasJob = call(send("POST", "/api/system/components/$id/install"), NasJob.serializer())

fun Api.hdmiSettings(): HdmiSettings = call(get("/api/system/hdmi"), HdmiSettings.serializer())
fun Api.saveHdmi(enabled: Boolean, account: String, remote: List<String>) {
    call(send("PUT", "/api/system/hdmi", json.encodeToString(HdmiSave.serializer(), HdmiSave(enabled, account, remote))), okSer)
}

/** The NAS answered 404: it is older than the route (update the NAS). */
fun Throwable.tooOld(): Boolean = (this as? ApiException)?.status == 404

// ---- Logic of the screens (tested in TvLogicTest) ----

/** The sections of the TV store, in order (the catalog's groups). */
val tvGroups = listOf("films", "channels", "video", "music", "sport", "games", "servers", "native", "android")

/** A section of the catalog as the add screen shows it. */
data class TvSection(val key: String, val apps: List<TvApp>)

private fun fold(s: String) = Normalizer.normalize(s, Normalizer.Form.NFD).replace(Regex("\\p{M}+"), "").lowercase()

/**
 * The catalog in sections: the store's groups in order with the services of
 * the NAS's country, then "other" (other countries); [filter] is "all", a
 * group or "other"; [query] searches the names, accents and case ignored.
 * Android apps only while Android is on.
 */
fun tvSections(all: List<TvApp>, query: String, filter: String, android: Boolean): List<TvSection> {
    val q = fold(query.trim())
    val shown = all.filter { a ->
        (a.kind != "android" || android) && (q.isEmpty() || fold(a.name).contains(q)) &&
            (filter == "all" || (if (filter == "other") a.other else a.group == filter && !a.other))
    }
    val out = tvGroups.mapNotNull { g -> shown.filter { it.group == g && !it.other }.takeIf { it.isNotEmpty() }?.let { TvSection(g, it) } }
    val other = shown.filter { it.other }
    return if (other.isEmpty()) out else out + TvSection("other", other)
}

/** The filters offered: all, the groups present, other countries. */
fun tvFilters(all: List<TvApp>, android: Boolean): List<String> =
    listOf("all") + tvGroups.filter { g -> all.any { it.group == g && !it.other && (g != "android" || android) } } + (if (all.any { it.other }) listOf("other") else emptyList())

/** Moves the entry at [from] one place up (-1) or down (+1). */
fun <T> List<T>.moved(from: Int, by: Int): List<T> {
    val to = from + by
    if (from !in indices || to !in indices) return this
    return toMutableList().also { val x = it.removeAt(from); it.add(to, x) }
}

/** The row as saved from the apps of the admin view. */
fun TvAppsAdmin.entries(): List<TvRowEntry> = row.map { TvRowEntry(it.id, it.hidden, it.server) }

/** The honest notes of an app, as keys the screen words: removed, linux, geo, gamepad. */
fun TvApp.noteKeys(): List<String> = buildList {
    if (removed) add("removed")
    if ("linux" in notes) add("linux")
    if ("geo" in notes && countries.isNotEmpty()) add("geo")
    if (gamepad) add("gamepad")
}

/** The keys of the remote; volume only on a NAS that says where it goes. */
fun remoteHasVolume(now: TvNow?): Boolean = now != null && now.volume.isNotEmpty()

/** Parses an app colour (#RRGGBB) to ARGB, [fallback] when it is not one. */
fun tvColor(hex: String, fallback: Long): Long {
    val h = hex.removePrefix("#")
    if (h.length != 6) return fallback
    return h.toLongOrNull(16)?.let { 0xFF000000 or it } ?: fallback
}
