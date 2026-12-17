package dev.margbug.mydouyin.tv.ui

import dev.margbug.mydouyin.tv.core.AuthModeStatus
import dev.margbug.mydouyin.tv.core.CoreClient
import dev.margbug.mydouyin.tv.core.CoreEndpoint
import dev.margbug.mydouyin.tv.core.Mode
import kotlinx.coroutines.runBlocking
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Test

class FanqieSmsLoginTest {

    private lateinit var server: MockWebServer
    private lateinit var client: CoreClient

    @Before
    fun setUp() {
        server = MockWebServer()
        server.start()
        val baseUrl = server.url("/").toString().trimEnd('/')
        client = CoreClient(CoreEndpoint(apiBaseUrl = baseUrl, token = "test-token"))
    }

    @After
    fun tearDown() {
        server.shutdown()
    }

    @Test
    fun modeSupportsSmsLoginMatchesFanqieAndCanSmsFlag() {
        assertTrue(modeSupportsSmsLogin(Mode.FANQIE, null))
        assertFalse(modeSupportsSmsLogin(Mode.BILI, null))
        assertTrue(modeSupportsSmsLogin(Mode.HONGGUO, AuthModeStatus(canSms = true)))
        assertFalse(modeSupportsSmsLogin(Mode.HONGGUO, AuthModeStatus(canSms = false)))
    }

    @Test
    fun smsSendAndVerifyHitExpectedEndpointsAndDecodeFields() = runBlocking {
        server.enqueue(
            MockResponse()
                .setResponseCode(200)
                .setHeader("Content-Type", "application/json")
                .setBody("""{"success":true,"maskedMobile":"+86 138******00","retrySeconds":60,"notice":"验证码已发送"}"""),
        )
        val sendResp = client.smsSend(Mode.FANQIE, "13800138000")
        assertTrue(sendResp.success)
        assertEquals("+86 138******00", sendResp.maskedMobile)
        assertEquals(60, sendResp.retrySeconds)
        val sendReq = server.takeRequest()
        assertEquals("POST", sendReq.method)
        assertEquals("/api/v1/auth/fanqie/sms/send", sendReq.path)
        assertTrue(sendReq.body.readUtf8().contains("13800138000"))

        server.enqueue(
            MockResponse()
                .setResponseCode(200)
                .setHeader("Content-Type", "application/json")
                .setBody("""{"success":true,"auth":{"signedIn":true,"account":"番茄电视读者","canSms":true,"canImport":true},"notice":"登录成功"}"""),
        )
        val verifyResp = client.smsVerify(Mode.FANQIE, "123456")
        assertTrue(verifyResp.success)
        assertEquals(true, verifyResp.auth?.signedIn)
        assertEquals("番茄电视读者", verifyResp.auth?.account)
        assertEquals(true, verifyResp.auth?.canSms)
        val verifyReq = server.takeRequest()
        assertEquals("POST", verifyReq.method)
        assertEquals("/api/v1/auth/fanqie/sms/verify", verifyReq.path)
        assertTrue(verifyReq.body.readUtf8().contains("123456"))
    }
}
