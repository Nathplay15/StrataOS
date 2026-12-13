package io.github.nathplay15.strataos.manage

import io.github.nathplay15.strataos.net.json
import io.github.nathplay15.strataos.net.manage.PublishedApp
import io.github.nathplay15.strataos.net.manage.PublishedDomain
import io.github.nathplay15.strataos.net.manage.PublishedLink
import io.github.nathplay15.strataos.net.manage.RemoteState
import io.github.nathplay15.strataos.net.manage.publishedApps
import io.github.nathplay15.strataos.net.manage.rasterIconUrl
import io.github.nathplay15.strataos.ui.web.appNavigationAllowed
import okhttp3.HttpUrl.Companion.toHttpUrlOrNull
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class RemoteTest {
    @Test
    fun parsesTheDomainsResponse() {
        val s = json.decodeFromString(
            RemoteState.serializer(),
            """{"enabled":true,"running":true,"email":"a@b.fr",
                "domains":[{"id":"1","host":"jellyfin.example.com","kind":"app","app":"jellyfin"},
                           {"id":"2","host":"nas.local","kind":"ui"}],
                "apps":[{"stack":"jellyfin","name":"Jellyfin","address":"http://nas.local:8096","status":"running"}],
                "dnsChallenge":true,"publicIp":"203.0.113.9"}""",
        )
        assertEquals(listOf(PublishedLink("Jellyfin", "https://jellyfin.example.com")), publishedApps(s))
    }

    @Test
    fun fallsBackToTheLocalAddress() {
        val s = RemoteState(
            enabled = true,
            apps = listOf(PublishedApp(stack = "jellyfin", name = "Jellyfin", address = "http://192.168.1.10:8096", status = "running")),
        )
        assertEquals(listOf(PublishedLink("Jellyfin", "http://192.168.1.10:8096")), publishedApps(s))
    }

    @Test
    fun publishedDomainKeptEvenWhenTheProxyIsDown() {
        val s = RemoteState(
            enabled = true, running = false,
            domains = listOf(PublishedDomain(host = "jellyfin.example.com", kind = "app", app = "jellyfin")),
            apps = listOf(PublishedApp(stack = "jellyfin", name = "Jellyfin", address = "http://192.168.1.10:8096", status = "running")),
        )
        // A published app keeps its HTTPS name even when the proxy is down:
        // its broken status is shown in the App Center, never a silent
        // fallback to the plain-HTTP local address.
        assertEquals(listOf(PublishedLink("Jellyfin", "https://jellyfin.example.com")), publishedApps(s))
    }

    @Test
    fun skipsAppsWithoutAddress() {
        val s = RemoteState(apps = listOf(PublishedApp(stack = "down", name = "Down", status = "exited")))
        assertEquals(emptyList<PublishedLink>(), publishedApps(s))
    }

    @Test
    fun parsesIconAndKeepsItInTheLink() {
        val s = json.decodeFromString(
            RemoteState.serializer(),
            """{"apps":[{"stack":"jellyfin","name":"Jellyfin","address":"http://nas:8096","status":"running",
                "icon":"https://cdn.jsdelivr.net/gh/homarr-labs/dashboard-icons/svg/jellyfin.svg"}]}""",
        )
        assertEquals("https://cdn.jsdelivr.net/gh/homarr-labs/dashboard-icons/svg/jellyfin.svg", publishedApps(s).single().icon)
    }

    @Test
    fun appNavigationStaysOnTheAppOrigin() {
        val base = "https://nas.local:7443".toHttpUrlOrNull()!!
        val initial = "https://jellyfin.example.com".toHttpUrlOrNull()
        assertTrue(appNavigationAllowed("https://jellyfin.example.com/login".toHttpUrlOrNull(), base, initial))
        assertTrue(appNavigationAllowed("http://nas.local:8096/".toHttpUrlOrNull(), base, initial))
        assertFalse(appNavigationAllowed("https://nas.local:7443/api/users".toHttpUrlOrNull(), base, initial))
        assertFalse(appNavigationAllowed("http://nas.local:7070/api/users".toHttpUrlOrNull(), base, initial))
        assertFalse(appNavigationAllowed("https://other.example.com/".toHttpUrlOrNull(), base, initial))
        assertFalse(appNavigationAllowed(null, base, initial))
    }

    @Test
    fun rasterIconVariants() {
        assertEquals(
            "https://cdn.jsdelivr.net/gh/homarr-labs/dashboard-icons/png/jellyfin.png",
            rasterIconUrl("https://cdn.jsdelivr.net/gh/homarr-labs/dashboard-icons/svg/jellyfin.svg"),
        )
        assertEquals(null, rasterIconUrl("https://example.com/icon.svg"))
        assertEquals("https://example.com/icon.png", rasterIconUrl("https://example.com/icon.png"))
        assertEquals(null, rasterIconUrl("not a url"))
    }

    @Test
    fun publishedAppKeepsItsHttpsNameWhenTheProxyIsDown() {
        // No silent fallback to the plain-HTTP local address for a published
        // app: the launcher keeps the HTTPS name, the status is shown in the
        // App Center.
        val s = RemoteState(
            enabled = false, running = false,
            domains = listOf(PublishedDomain(host = "jellyfin.example.com", kind = "app", app = "jellyfin")),
            apps = listOf(
                PublishedApp(stack = "jellyfin", name = "Jellyfin", address = "http://nas:8096"),
                PublishedApp(stack = "files", name = "Files", address = "http://nas:8080"),
            ),
        )
        assertEquals(
            listOf("https://jellyfin.example.com", "http://nas:8080"),
            publishedApps(s).map { it.url },
        )
    }
}
