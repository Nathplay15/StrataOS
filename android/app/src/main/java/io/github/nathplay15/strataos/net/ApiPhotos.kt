package io.github.nathplay15.strataos.net

import kotlinx.serialization.Serializable
import kotlinx.serialization.builtins.ListSerializer
import kotlinx.serialization.json.JsonObject
import okhttp3.HttpUrl

// The Photos app of the NAS (api/h_photos.go, h_albums.go).

@Serializable data class Photo(val path: String = "", val date: Long = 0, val mtime: Long = 0, val size: Long = 0, val video: Boolean = false) {
    val name get() = path.substringAfterLast('/')
}
@Serializable data class PhotoPage(
    val installed: Boolean = true, val total: Int = 0, val items: List<Photo> = emptyList(), val running: Boolean = false,
    val folders: List<String>? = null,
)
@Serializable data class Album(val id: String = "", val name: String = "", val count: Int = 0, val cover: String = "", val created: String = "", val shared: Boolean = false,
    val from: String = "", val with: List<String> = emptyList())

@Serializable private data class NewAlbum(val name: String, val items: List<String>)
@Serializable private data class AlbumChange(val name: String = "", val add: List<String> = emptyList(), val remove: List<String> = emptyList())
@Serializable private data class AlbumId(val id: String = "")
@Serializable private data class AlbumShare(val with: List<String>)

/** Shares an album of mine with other accounts (read-only for them); an empty list takes the sharing off. */
fun Api.shareAlbum(id: String, with: List<String>) =
    call(request(url("/api/photos/albums/$id/share")).put(body(AlbumShare(with))).build(), kotlinx.serialization.json.JsonObject.serializer())

/** A page of the timeline (newest first), of an album, of a search, or of the favourites (NAS 0.24+). */
fun Api.photos(offset: Int, limit: Int, album: String = "", q: String = "", favorites: Boolean = false): PhotoPage {
    val query = buildList {
        add("offset" to offset.toString()); add("limit" to limit.toString())
        if (album.isNotEmpty()) add("album" to album)
        if (favorites) add("favorites" to "1")
        if (q.isNotBlank()) add("q" to q.trim())
    }
    return call(get("/api/photos", *query.toTypedArray()), PhotoPage.serializer())
}

/** Thumbnail of an indexed photo or video: "s" (360 px) or "l" (1600 px). */
fun Api.photoThumbUrl(path: String, size: String): HttpUrl = url("/api/photos/thumb", "path" to path, "size" to size)

fun Api.albums(): List<Album> = call(get("/api/photos/albums"), ListSerializer(Album.serializer()))
fun Api.createAlbum(name: String, items: List<String>): String =
    call(request(url("/api/photos/albums")).post(body(NewAlbum(name, items))).build(), AlbumId.serializer()).id
fun Api.changeAlbum(id: String, name: String = "", add: List<String> = emptyList(), remove: List<String> = emptyList()) {
    call(request(url("/api/photos/albums/$id")).put(body(AlbumChange(name, add, remove))).build(), JsonObject.serializer())
}
fun Api.deleteAlbum(id: String) {
    call(request(url("/api/photos/albums/$id")).delete().build(), JsonObject.serializer())
}

// Favourite photos and videos (NAS 0.24, api/h_photos_fav.go): per account,
// kept on the NAS and shared with the web. An older NAS answers 404 to
// GET /api/favorites (no feature flag in /api/mobile/info): the hearts stay
// hidden there. PUT answers 404 too when one of the paths cannot be opened by
// this account (nothing is added then).

@Serializable private data class FavoritePaths(val paths: List<String> = emptyList())
@Serializable private data class FavoriteChange(val paths: List<String>, val on: Boolean)

/** The most paths one PUT /api/favorites may carry. */
const val FAVORITES_BATCH = 1000

/** The favourite paths this account may still open, or null when the NAS is older than 0.24. */
fun Api.favorites(): Set<String>? = try {
    call(get("/api/favorites"), FavoritePaths.serializer()).paths.toSet()
} catch (e: ApiException) {
    if (e.status == 404) null else throw e
}

/**
 * Adds ([on]) or removes favourites, in batches of [FAVORITES_BATCH]; returns
 * the favourites as the NAS has them afterwards.
 */
fun Api.setFavorites(paths: Collection<String>, on: Boolean): Set<String> {
    var now: Set<String>? = null
    for (batch in paths.distinct().chunked(FAVORITES_BATCH)) {
        now = call(request(url("/api/favorites")).put(body(FavoriteChange(batch, on))).build(), FavoritePaths.serializer()).paths.toSet()
    }
    return now ?: favorites().orEmpty()
}

/** What the heart of a selection does: add when one of them is not a favourite yet, else remove (as on the web). */
fun favoriteTarget(selection: Collection<String>, favorites: Set<String>): Boolean = selection.any { it !in favorites }
