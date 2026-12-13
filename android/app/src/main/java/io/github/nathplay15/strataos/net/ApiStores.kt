package io.github.nathplay15.strataos.net

import io.github.nathplay15.strataos.net.manage.NasJob
import io.github.nathplay15.strataos.net.manage.okSer
import io.github.nathplay15.strataos.net.manage.send
import kotlinx.serialization.Serializable
import kotlinx.serialization.builtins.ListSerializer
import java.security.SecureRandom

// Community stores of the NAS Store (api/h_market.go, NAS 0.10; the add
// with a preview reworked in 0.17.1): CasaOS, ZimaOS and Portainer stores or
// StrataOS catalogs, added by their address (pinned by checksum, or signed),
// their apps installed after the permissions they need are approved.

@Serializable data class InvalidApp(val id: String = "", val error: String = "")
@Serializable data class RejectGroup(val reason: String = "", val count: Int = 0, val apps: List<String> = emptyList())
@Serializable data class CatalogSource(
    val id: String = "", val url: String = "", val kind: String = "", val name: String = "", val publicKey: String = "", val sha256: String = "",
    val commit: String = "", val refreshed: String = "", val lastError: String = "", val pending: String = "", val trust: String = "",
    val apps: Int = 0, val invalid: List<InvalidApp> = emptyList(), val rejected: List<RejectGroup> = emptyList(),
)
/** The preview of a store before it is added ("Add this store"). */
@Serializable data class SourcePreview(
    val url: String = "", val kind: String = "", val sha256: String = "", val commit: String = "", val name: String = "", val maintainer: String = "",
    val apps: Int = 0, val invalid: List<InvalidApp> = emptyList(), val rejected: List<RejectGroup> = emptyList(), val signed: Boolean = false,
)
@Serializable data class AddSourceAnswer(val confirm: SourcePreview? = null, val id: String = "", val name: String = "")
@Serializable data class CommunityApp(
    val id: String = "", val name: String = "", val version: String = "", val maintainer: String = "", val description: String = "",
    val category: String = "", val icon: String = "", val homepage: String = "", val webPort: String = "", val vars: List<AppVar> = emptyList(),
    val compose: String = "", val source: String = "", val sourceName: String = "",
)
@Serializable data class CommunityInstalled(
    val stack: String = "", val source: String = "", val sourceName: String = "", val app: String = "", val name: String = "", val version: String = "",
    val icon: String = "", val status: String = "", val latest: String = "", val update: Boolean = false, val port: String = "",
    // HTTPS domain already published for this stack; empty keeps the HTTP port.
    val url: String = "", val exposure: AppExposure? = null, val orphaned: Boolean = false,
)
@Serializable data class CommunityData(val sources: List<CatalogSource> = emptyList(), val apps: List<CommunityApp> = emptyList(), val installed: List<CommunityInstalled> = emptyList())

@Serializable data class GrantMount(val service: String = "", val source: String = "", val target: String = "", val readOnly: Boolean = false)
@Serializable data class GrantPort(val service: String = "", val hostIp: String = "", val published: String = "", val target: String = "", val protocol: String = "")
@Serializable data class Grants(
    val images: List<String> = emptyList(), val ports: List<GrantPort> = emptyList(), val folders: List<GrantMount> = emptyList(),
    val hostPaths: List<GrantMount> = emptyList(), val volumes: List<String> = emptyList(), val privileged: List<String> = emptyList(),
    val hostNetwork: List<String> = emptyList(), val hostNamespaces: List<String> = emptyList(), val devices: List<String> = emptyList(),
    val capabilities: List<String> = emptyList(), val securityOpts: List<String> = emptyList(), val dockerSocket: Boolean = false,
)
/** What an install needs approved, and what is approved (the same shape). */
@Serializable data class Approval(
    val hostPaths: List<String> = emptyList(), val privileged: Boolean = false, val hostNetwork: Boolean = false, val hostNamespaces: Boolean = false,
    val devices: List<String> = emptyList(), val capabilities: List<String> = emptyList(), val securityOpts: List<String> = emptyList(),
)
@Serializable data class CommunityCheck(val grants: Grants = Grants(), val required: Approval = Approval(), val previous: Approval? = null, val version: String = "", val from: String = "")

@Serializable private data class AddSource(val url: String, val publicKey: String, val sha256: String)
@Serializable private data class AcceptSource(val sha256: String)
@Serializable private data class CommunityValues(val name: String, val values: Map<String, String>)
@Serializable private data class CommunityInstall(val name: String, val values: Map<String, String>, val approve: Approval)
@Serializable private data class StackUpdate(val approve: Approval)

fun Api.communityStores(): List<CatalogSource> = call(get("/api/apps/sources"), ListSerializer(CatalogSource.serializer()))
/** Without [sha256]: the preview (nothing saved); with the previewed checksum: added. */
fun Api.addStore(url: String, publicKey: String, sha256: String): AddSourceAnswer =
    call(request(url("/api/apps/sources")).post(body(AddSource(url.trim(), publicKey.trim(), sha256))).build(), AddSourceAnswer.serializer())
fun Api.refreshStore(id: String) { call(send("POST", "/api/apps/sources/$id/refresh"), okSer) }
fun Api.acceptStore(id: String, sha256: String) { call(request(url("/api/apps/sources/$id/accept")).post(body(AcceptSource(sha256))).build(), okSer) }
fun Api.removeStore(id: String) { call(send("DELETE", "/api/apps/sources/$id"), okSer) }
fun Api.community(): CommunityData = call(get("/api/apps/community"), CommunityData.serializer())
fun Api.communityCheck(a: CommunityApp, name: String, values: Map<String, String>): CommunityCheck =
    call(request(url("/api/apps/community/${a.source}/${a.id}/check")).post(body(CommunityValues(name, values))).build(), CommunityCheck.serializer())
fun Api.communityInstall(a: CommunityApp, name: String, values: Map<String, String>, approve: Approval): NasJob =
    call(request(url("/api/apps/community/${a.source}/${a.id}/install")).post(body(CommunityInstall(name, values, approve))).build(), NasJob.serializer())
fun Api.communityStackCheck(stack: String): CommunityCheck = call(send("POST", "/api/apps/community/stacks/$stack/check"), CommunityCheck.serializer())
fun Api.communityStackUpdate(stack: String, approve: Approval): NasJob =
    call(request(url("/api/apps/community/stacks/$stack/update")).post(body(StackUpdate(approve))).build(), NasJob.serializer())

// ---- Logic of the screens (tested in StoresLogicTest) ----

/** A known store, checked with this version of StrataOS (the web interface's list, 0.17.1). */
data class SuggestedStore(val name: String, val url: String)
val suggestedStores = listOf(
    SuggestedStore("CasaOS", "https://github.com/IceWhaleTech/CasaOS-AppStore"),
    SuggestedStore("CasaOS Coolstore", "https://casaos-appstore.paodayag.dev/coolstore.zip"),
    SuggestedStore("LinuxServer.io", "https://casaos-appstore.paodayag.dev/linuxserver.zip"),
    SuggestedStore("Play AppStore", "https://play.cuse.eu.org/store.json"),
    SuggestedStore("Lintuxer Apps", "https://chicohaager.github.io/zima-appstore/store.json"),
    SuggestedStore("Portainer", "https://raw.githubusercontent.com/portainer/templates/v3/templates.json"),
    SuggestedStore("Portainer templates (Lissy93)", "https://raw.githubusercontent.com/Lissy93/portainer-templates/main/templates.json"),
)

/** One risky grant to approve: [kind] privileged, hostPath, hostNetwork, hostNamespaces, device, capability, securityOpt. */
data class Risk(val kind: String, val value: String, val danger: Boolean, val new: Boolean)

/** The grants an install needs approved, one checkbox each; [new]: not approved before (an update). */
fun risks(c: CommunityCheck): List<Risk> = buildList {
    val r = c.required
    val p = c.previous
    if (r.privileged) add(Risk("privileged", c.grants.privileged.joinToString(", "), true, p != null && !p.privileged))
    r.hostPaths.forEach { add(Risk("hostPath", it, c.grants.dockerSocket, p != null && it !in p.hostPaths)) }
    if (r.hostNetwork) add(Risk("hostNetwork", c.grants.hostNetwork.joinToString(", "), false, p != null && !p.hostNetwork))
    if (r.hostNamespaces) add(Risk("hostNamespaces", c.grants.hostNamespaces.joinToString(", "), true, p != null && !p.hostNamespaces))
    r.devices.forEach { add(Risk("device", it, false, p != null && it !in p.devices)) }
    r.capabilities.forEach { add(Risk("capability", it, it == "ALL" || it.endsWith("SYS_ADMIN"), p != null && it !in p.capabilities)) }
    r.securityOpts.forEach { add(Risk("securityOpt", it, true, p != null && it !in p.securityOpts)) }
}

/** The approval that the ticked risks make. */
fun approvalOf(ticked: Collection<Risk>): Approval = Approval(
    hostPaths = ticked.filter { it.kind == "hostPath" }.map { it.value },
    privileged = ticked.any { it.kind == "privileged" },
    hostNetwork = ticked.any { it.kind == "hostNetwork" },
    hostNamespaces = ticked.any { it.kind == "hostNamespaces" },
    devices = ticked.filter { it.kind == "device" }.map { it.value },
    capabilities = ticked.filter { it.kind == "capability" }.map { it.value },
    securityOpts = ticked.filter { it.kind == "securityOpt" }.map { it.value },
)

/** Every required grant is approved. */
fun covered(req: Approval, a: Approval): Boolean =
    (!req.privileged || a.privileged) && (!req.hostNetwork || a.hostNetwork) && (!req.hostNamespaces || a.hostNamespaces) &&
        a.hostPaths.containsAll(req.hostPaths) && a.devices.containsAll(req.devices) && a.capabilities.containsAll(req.capabilities) &&
        a.securityOpts.containsAll(req.securityOpts)

/** The community apps not installed yet matching [query], and the installed ones matching it. */
fun communityLists(d: CommunityData, query: String): Pair<List<CommunityInstalled>, List<CommunityApp>> {
    val q = query.trim().lowercase()
    fun match(vararg f: String) = q.isEmpty() || f.joinToString(" ").lowercase().contains(q)
    val taken = d.installed.map { it.source + "/" + it.app }.toSet()
    return d.installed.filter { match(it.name, it.sourceName) } to
        d.apps.filter { (it.source + "/" + it.id) !in taken && match(it.name, it.description, it.category, it.sourceName) }
}

private val secretChars = "abcdefghijkmnopqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ23456789"
/** A password for an app's settings (the web interface's alphabet, no look-alike letters). */
fun randomSecret(length: Int = 18): String {
    val r = SecureRandom()
    return (1..length.coerceIn(8, 64)).map { secretChars[r.nextInt(secretChars.length)] }.joinToString("")
}

/** The first values of a community app's settings: its defaults, passwords made up. */
fun initialValues(a: CommunityApp): Map<String, String> = a.vars.associate { v -> v.key to if (v.type == "password") randomSecret(if (v.length > 0) v.length else 18) else v.default }
