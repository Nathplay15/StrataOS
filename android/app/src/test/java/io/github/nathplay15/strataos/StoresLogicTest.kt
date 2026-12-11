package io.github.nathplay15.strataos

import io.github.nathplay15.strataos.net.AddSourceAnswer
import io.github.nathplay15.strataos.net.AppVar
import io.github.nathplay15.strataos.net.Approval
import io.github.nathplay15.strataos.net.CommunityApp
import io.github.nathplay15.strataos.net.CommunityCheck
import io.github.nathplay15.strataos.net.CommunityData
import io.github.nathplay15.strataos.net.CommunityInstalled
import io.github.nathplay15.strataos.net.approvalOf
import io.github.nathplay15.strataos.net.communityLists
import io.github.nathplay15.strataos.net.covered
import io.github.nathplay15.strataos.net.initialValues
import io.github.nathplay15.strataos.net.json
import io.github.nathplay15.strataos.net.randomSecret
import io.github.nathplay15.strataos.net.risks
import io.github.nathplay15.strataos.net.suggestedStores
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class StoresLogicTest {
    @Test fun previewThenAdded() {
        val p = json.decodeFromString(AddSourceAnswer.serializer(), """{"confirm":{"url":"https://x.test/s.json","kind":"portainer","sha256":"ab","name":"X","apps":12,"invalid":null,"rejected":[{"reason":"no image","count":2,"apps":["a","b"]}],"signed":false}}""")
        assertNotNull(p.confirm)
        assertEquals(12, p.confirm!!.apps)
        assertEquals(2, p.confirm!!.rejected.single().count)
        val added = json.decodeFromString(AddSourceAnswer.serializer(), """{"id":"x1","name":"X"}""")
        assertNull(added.confirm)
    }

    private val check = json.decodeFromString(CommunityCheck.serializer(), """{
        "grants":{"images":["nginx"],"ports":[],"folders":[],"hostPaths":[{"service":"web","source":"/var/run/docker.sock","target":"/var/run/docker.sock"}],
          "volumes":[],"privileged":["web"],"hostNetwork":[],"hostNamespaces":[],"devices":["/dev/dri"],"capabilities":["NET_ADMIN"],"securityOpts":[],"dockerSocket":true},
        "required":{"hostPaths":["/var/run/docker.sock"],"privileged":true,"devices":["/dev/dri"],"capabilities":["NET_ADMIN"]},
        "previous":{"hostPaths":["/var/run/docker.sock"],"devices":["/dev/dri"]},"version":"2","from":"1"}""")

    @Test fun everyRequiredGrantIsOneCheckbox() {
        val r = risks(check)
        assertEquals(listOf("privileged", "hostPath", "device", "capability"), r.map { it.kind })
        // Docker's socket is dangerous; on an update only what was not approved before is new.
        assertTrue(r.first { it.kind == "hostPath" }.danger)
        assertEquals(listOf(true, false, false, true), r.map { it.new })
    }

    @Test fun approvalCoversOnlyWhenAllAreTicked() {
        val r = risks(check)
        assertFalse(covered(check.required, approvalOf(r.drop(1))))
        assertTrue(covered(check.required, approvalOf(r)))
        assertTrue(covered(Approval(), Approval()))
        val a = approvalOf(r)
        assertTrue(a.privileged)
        assertEquals(listOf("/var/run/docker.sock"), a.hostPaths)
        assertFalse(a.hostNetwork)
    }

    @Test fun installedAppsLeaveTheList() {
        val d = CommunityData(
            apps = listOf(CommunityApp(id = "jelly", name = "Jellyfin", source = "s1", sourceName = "CasaOS"), CommunityApp(id = "nc", name = "Nextcloud", source = "s1", description = "Files")),
            installed = listOf(CommunityInstalled(stack = "jelly", source = "s1", app = "jelly", name = "Jellyfin")),
        )
        val (inst, apps) = communityLists(d, "")
        assertEquals(1, inst.size)
        assertEquals(listOf("nc"), apps.map { it.id })
        assertEquals(listOf("nc"), communityLists(d, "files").second.map { it.id })
        assertTrue(communityLists(d, "zzz").first.isEmpty())
    }

    @Test fun passwordsAreMadeUp() {
        val v = initialValues(CommunityApp(vars = listOf(AppVar(key = "PW", type = "password", length = 24), AppVar(key = "TZ", default = "Europe/Paris"))))
        assertEquals(24, v["PW"]!!.length)
        assertEquals("Europe/Paris", v["TZ"])
        assertTrue(randomSecret().all { it.isLetterOrDigit() })
        assertEquals(8, randomSecret(2).length)
    }

    @Test fun suggestionsAreHttps() {
        assertTrue(suggestedStores.isNotEmpty())
        assertTrue(suggestedStores.all { it.url.startsWith("https://") })
    }
}
