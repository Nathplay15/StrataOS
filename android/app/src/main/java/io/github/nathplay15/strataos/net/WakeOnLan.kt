package io.github.nathplay15.strataos.net

import java.net.DatagramPacket
import java.net.DatagramSocket
import java.net.InetAddress
import kotlinx.serialization.Serializable

/** A network card of the NAS with Wake-on-LAN on (GET /api/energy/wakeinfo). */
@Serializable
data class WakeCard(val iface: String = "", val mac: String, val broadcasts: List<String> = emptyList())

/** What the app keeps to wake the NAS when it sleeps or is off. */
@Serializable
data class WakeInfo(val cards: List<WakeCard> = emptyList(), val port: Int = 9, val hostname: String = "")

/** Wake-on-LAN: a magic packet (6 × 0xFF, then 16 × the MAC address) sent by UDP broadcast. */
object WakeOnLan {
    private val macRe = Regex("^([0-9a-fA-F]{2}[:-]){5}[0-9a-fA-F]{2}$")

    fun parseMac(s: String): ByteArray? {
        val t = s.trim()
        if (!macRe.matches(t)) return null
        return t.split(':', '-').map { it.toInt(16).toByte() }.toByteArray()
    }

    fun packet(mac: ByteArray): ByteArray {
        require(mac.size == 6)
        return ByteArray(6) { 0xFF.toByte() } + ByteArray(16 * 6) { mac[it % 6] }
    }

    /** The broadcast addresses of the NAS's networks, then the limited broadcast. */
    fun targets(info: WakeInfo): List<String> =
        (info.cards.flatMap { it.broadcasts } + "255.255.255.255").filter { Regex("^\\d{1,3}(\\.\\d{1,3}){3}$").matches(it) }.distinct()

    /** Sends the packets (blocking: call it off the main thread); returns how many left. */
    fun send(info: WakeInfo): Int {
        var sent = 0
        val port = info.port.takeIf { it in 1..65535 } ?: 9
        DatagramSocket().use { sock ->
            sock.broadcast = true
            for (card in info.cards) {
                val p = packet(parseMac(card.mac) ?: continue)
                for (t in targets(info)) {
                    runCatching { sock.send(DatagramPacket(p, p.size, InetAddress.getByName(t), port)); sent++ }
                }
            }
        }
        return sent
    }
}
