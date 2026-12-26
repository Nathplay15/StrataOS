package io.github.nathplay15.strataos

import io.github.nathplay15.strataos.net.Api
import io.github.nathplay15.strataos.net.ApiException
import io.github.nathplay15.strataos.net.FAVORITES_BATCH
import io.github.nathplay15.strataos.net.favoriteTarget
import io.github.nathplay15.strataos.net.favorites
import io.github.nathplay15.strataos.net.photos
import io.github.nathplay15.strataos.net.setFavorites
import io.github.nathplay15.strataos.ui.photos.FavoriteState
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.boolean
import kotlinx.serialization.json.jsonArray
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import okhttp3.OkHttpClient
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Assert.fail
import org.junit.Before
import org.junit.Test

/** Favourite photos and videos (NAS 0.24): API client and the state behind the hearts. */
class PhotoFavoritesTest {
    private lateinit var nas: MockWebServer
    private lateinit var api: Api

    @Before fun start() {
        nas = MockWebServer()
        nas.start()
        api = Api(nas.url("/").toString(), OkHttpClient(), "tok")
    }

    @After fun stop() = nas.shutdown()

    private fun ok(body: String) = nas.enqueue(MockResponse().setBody(body).setHeader("Content-Type", "application/json"))
    private fun status(code: Int, msg: String) = nas.enqueue(MockResponse().setResponseCode(code).setBody("""{"error":"$msg"}"""))

    @Test fun listAndOlderNas() {
        ok("""{"paths":["/srv/strata/main/a.jpg","/srv/strata/main/b.mp4"]}""")
        assertEquals(setOf("/srv/strata/main/a.jpg", "/srv/strata/main/b.mp4"), api.favorites())
        val r = nas.takeRequest()
        assertEquals("GET", r.method)
        assertEquals("/api/favorites", r.path)
        assertEquals("Bearer tok", r.getHeader("Authorization"))

        // Go sends a nil slice as null.
        ok("""{"paths":null}""")
        assertEquals(emptySet<String>(), api.favorites())

        // A NAS before 0.24: "unknown endpoint".
        status(404, "unknown endpoint")
        assertNull(api.favorites())

        status(500, "boom")
        try {
            api.favorites(); fail("500 must throw")
        } catch (e: ApiException) {
            assertEquals(500, e.status)
        }
    }

    @Test fun putBody() {
        ok("""{"changed":1,"paths":["/srv/strata/main/a.jpg"]}""")
        assertEquals(setOf("/srv/strata/main/a.jpg"), api.setFavorites(listOf("/srv/strata/main/a.jpg", "/srv/strata/main/a.jpg"), true))
        val r = nas.takeRequest()
        assertEquals("PUT", r.method)
        assertEquals("/api/favorites", r.path)
        val body = Json.parseToJsonElement(r.body.readUtf8()).jsonObject
        assertEquals(listOf("/srv/strata/main/a.jpg"), body["paths"]!!.jsonArray.map { it.jsonPrimitive.content })
        assertTrue(body["on"]!!.jsonPrimitive.boolean)

        ok("""{"changed":1,"paths":[]}""")
        assertEquals(emptySet<String>(), api.setFavorites(listOf("/srv/strata/main/a.jpg"), false))
        assertFalse(Json.parseToJsonElement(nas.takeRequest().body.readUtf8()).jsonObject["on"]!!.jsonPrimitive.boolean)
    }

    @Test fun batchesOf1000() {
        val many = (1..2500).map { "/srv/strata/main/p$it.jpg" }
        repeat(3) { ok("""{"changed":1000,"paths":["/srv/strata/main/p1.jpg"]}""") }
        api.setFavorites(many, true)
        val sizes = (1..3).map { Json.parseToJsonElement(nas.takeRequest().body.readUtf8()).jsonObject["paths"]!!.jsonArray.size }
        assertEquals(listOf(FAVORITES_BATCH, FAVORITES_BATCH, 500), sizes)
        assertEquals(3, nas.requestCount)
    }

    @Test fun refusedPathIsAnError() {
        status(404, "photo not found")
        try {
            api.setFavorites(listOf("/srv/strata/admin/secret.png"), true); fail("404 must throw")
        } catch (e: ApiException) {
            assertEquals(404, e.status)
        }
    }

    @Test fun favoritesPage() {
        ok("""{"installed":true,"total":1,"items":[{"path":"/srv/strata/main/a.jpg","date":1,"mtime":2,"size":3}]}""")
        val page = api.photos(0, 300, favorites = true)
        assertEquals(1, page.total)
        val url = nas.takeRequest().requestUrl!!
        assertEquals("/api/photos", url.encodedPath)
        assertEquals("1", url.queryParameter("favorites"))
        assertNull(url.queryParameter("album"))

        ok("""{"installed":true,"total":0,"items":[]}""")
        api.photos(0, 300)
        assertNull(nas.takeRequest().requestUrl!!.queryParameter("favorites"))
    }

    @Test fun selectionTarget() {
        val favs = setOf("a", "b")
        assertFalse(favoriteTarget(listOf("a", "b"), favs)) // all favourites: remove
        assertTrue(favoriteTarget(listOf("a", "c"), favs)) // one is not: add
        assertTrue(favoriteTarget(listOf("c"), emptySet()))
    }

    @Test fun stateLoadAndToggle() {
        val s = FavoriteState()
        status(404, "unknown endpoint")
        s.load(api)
        assertFalse(s.supported) // older NAS: hearts hidden

        // A network problem before the first list: hidden too, no error.
        val down = Api("http://127.0.0.1:1/", OkHttpClient(), "tok")
        s.load(down)
        assertFalse(s.supported)

        ok("""{"paths":["/a.jpg"]}""")
        s.load(api)
        assertTrue(s.supported)
        assertTrue("/a.jpg" in s)

        ok("""{"changed":1,"paths":["/a.jpg","/b.jpg"]}""")
        assertTrue(s.toggle(api, listOf("/a.jpg", "/b.jpg")))
        assertEquals(setOf("/a.jpg", "/b.jpg"), s.paths)
        assertEquals(1, s.changes)

        ok("""{"changed":2,"paths":[]}""")
        assertFalse(s.toggle(api, listOf("/a.jpg", "/b.jpg")))
        assertTrue(s.paths.isEmpty())
        assertEquals(2, s.changes)
        nas.takeRequest(); nas.takeRequest(); nas.takeRequest()
        assertFalse(Json.parseToJsonElement(nas.takeRequest().body.readUtf8()).jsonObject["on"]!!.jsonPrimitive.boolean)

        // Once supported, a failed reload keeps the hearts and reports the error.
        try {
            s.load(down); fail("must throw once supported")
        } catch (_: Exception) {}
        assertTrue(s.supported)
    }
}
