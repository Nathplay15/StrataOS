package io.github.nathplay15.strataos

import io.github.nathplay15.strataos.net.WakeCard
import io.github.nathplay15.strataos.net.WakeInfo
import io.github.nathplay15.strataos.net.WakeOnLan
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test

class WakeOnLanTest {
    @Test
    fun magicPacket() {
        val mac = WakeOnLan.parseMac("52:54:00:12:34:56")!!
        val p = WakeOnLan.packet(mac)
        assertEquals(102, p.size)
        for (i in 0 until 6) assertEquals(0xFF.toByte(), p[i])
        assertEquals(0x52.toByte(), p[6])
        assertEquals(0x56.toByte(), p[101])
        assertNull(WakeOnLan.parseMac("52:54:00:12:34"))
        assertNull(WakeOnLan.parseMac("zz:54:00:12:34:56"))
    }

    @Test
    fun targets() {
        val info = WakeInfo(listOf(WakeCard("eth0", "52:54:00:12:34:56", listOf("192.0.2.255", "bad")), WakeCard("eth1", "52:54:00:12:34:57", listOf("192.0.2.255"))))
        assertEquals(listOf("192.0.2.255", "255.255.255.255"), WakeOnLan.targets(info))
    }
}
