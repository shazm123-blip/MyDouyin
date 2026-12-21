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
    fun modeSupportsSmsLoginMatchesHongguoAndCanSmsFlag() {
        assertTrue(modeSupportsSmsLogin(Mode.HONGGUO, null))
        assertFalse(modeSupportsSmsLogin(Mode.BILI, null))
        assertTrue(modeSupportsSmsLogin(Mode.YOUTUBE, AuthModeStatus(canSms = true)))
        assertFalse(modeSupportsSmsLogin(Mode.YOUTUBE, AuthModeStatus(canSms = false)))
    }

    @Test
    fun smsSendAndVerifyHitExpectedEndpointsAndDecodeFields() = runBlocking {
        server.enqueue(
            MockResponse()
                .setResponseCode(200)
                .setHeader("Content-Type", "application/json")
                .setBody("""{"success":true,"maskedMobile":"+86 139******00","retrySeconds":60,"notice":"验证码已发送"}"""),
        )
        val hgSend = client.smsSend(Mode.HONGGUO, "13900139000")
        assertTrue(hgSend.success)
        assertEquals("+86 139******00", hgSend.maskedMobile)
        assertEquals(60, hgSend.retrySeconds)
        val hgSendReq = server.takeRequest()
        assertEquals("POST", hgSendReq.method)
        assertEquals("/api/v1/auth/hongguo/sms/send", hgSendReq.path)
        assertTrue(hgSendReq.body.readUtf8().contains("13900139000"))

        server.enqueue(
            MockResponse()
                .setResponseCode(200)
                .setHeader("Content-Type", "application/json")
                .setBody("""{"success":true,"auth":{"signedIn":true,"account":"红果电视用户","canQr":true,"canSms":true},"notice":"登录成功"}"""),
        )
        val hgVerify = client.smsVerify(Mode.HONGGUO, "654321")
        assertTrue(hgVerify.success)
        assertEquals("红果电视用户", hgVerify.auth?.account)
        assertEquals(true, hgVerify.auth?.canSms)
        val hgVerifyReq = server.takeRequest()
        assertEquals("POST", hgVerifyReq.method)
        assertEquals("/api/v1/auth/hongguo/sms/verify", hgVerifyReq.path)
    }
}
