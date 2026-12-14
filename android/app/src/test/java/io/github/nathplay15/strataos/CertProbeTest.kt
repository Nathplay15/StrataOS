package io.github.nathplay15.strataos

import io.github.nathplay15.strataos.net.isPubliclyTrusted
import java.security.cert.CertificateException
import java.security.cert.CertificateFactory
import java.security.cert.X509Certificate
import javax.net.ssl.X509TrustManager
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class CertProbeTest {
    private fun cert(name: String): X509Certificate =
        javaClass.classLoader!!.getResourceAsStream(name).use { CertificateFactory.getInstance("X.509").generateCertificate(it) as X509Certificate }

    private val nas = cert("ca.pem") // SAN DNS:nas.example.com, IP:192.168.1.10

    /** Stands for the system CAs: trusts only [trusted]. */
    private fun system(vararg trusted: X509Certificate) = object : X509TrustManager {
        override fun checkClientTrusted(chain: Array<out X509Certificate>, authType: String) = Unit
        override fun checkServerTrusted(chain: Array<out X509Certificate>, authType: String) {
            if (chain[0] !in trusted) throw CertificateException("not trusted")
        }
        override fun getAcceptedIssuers(): Array<X509Certificate> = emptyArray()
    }

    @Test fun caCertificateForThisHostIsPubliclyTrusted() {
        assertTrue(isPubliclyTrusted("nas.example.com", arrayOf(nas), system(nas)))
        assertTrue(isPubliclyTrusted("192.168.1.10", arrayOf(nas), system(nas)))
    }

    @Test fun caCertificateForAnotherHostIsNot() {
        // A valid CA certificate for the attacker's own domain, presented
        // for the NAS address, must go through trust-on-first-use.
        assertFalse(isPubliclyTrusted("other.example.com", arrayOf(nas), system(nas)))
        assertFalse(isPubliclyTrusted("192.168.1.11", arrayOf(nas), system(nas)))
    }

    @Test fun rightHostButUntrustedChainIsNot() {
        assertFalse(isPubliclyTrusted("nas.example.com", arrayOf(nas), system()))
    }
}
