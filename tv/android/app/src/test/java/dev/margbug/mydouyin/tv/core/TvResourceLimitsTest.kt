package dev.margbug.mydouyin.tv.core

import android.os.Environment
import dev.margbug.mydouyin.tv.image.copyCoverTo
import dev.margbug.mydouyin.tv.image.saveImage
import dev.margbug.mydouyin.tv.player.SubtitleParser
import java.io.ByteArrayOutputStream
import java.io.IOException
import kotlinx.coroutines.runBlocking
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer
import okio.Buffer
import org.junit.Assert.*
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.RuntimeEnvironment
import org.robolectric.annotation.Config

@RunWith(RobolectricTestRunner::class)
@Config(sdk = [28])
class TvResourceLimitsTest {
    @Test fun chunkedSubtitleLimitAndCueCountAreBothEnforced() {
        MockWebServer().use { server ->
            server.start()
            val client = CoreClient(CoreEndpoint(server.url("/").toString()))
            server.enqueue(MockResponse().setChunkedBody("x".repeat(MAX_SUBTITLE_BYTES.toInt() + 1), 32 * 1024))
            val error = runCatching { runBlocking { client.subtitleText("/tracks") } }.exceptionOrNull()
            assertTrue(error is IOException)
            val cue = "00:00.000 --> 00:01.000\nline\n\n"
            val text = cue.repeat(SubtitleParser.MAX_CUES + 1)
            assertEquals(SubtitleParser.MAX_CUES, SubtitleParser.parse(text).size)
        }
    }

    @Test fun coverCopyIsBoundedAndRejectsTheFirstByteOverLimit() {
        val input = ByteArray(150_000) { it.toByte() }
        val output = object : ByteArrayOutputStream() {
            override fun write(bytes: ByteArray, offset: Int, len: Int) {
                assertTrue(len <= 64 * 1024)
                super.write(bytes, offset, len)
            }
        }
        input.inputStream().copyCoverTo(output, input.size.toLong())
        assertArrayEquals(input, output.toByteArray())
        output.reset()
        assertTrue(runCatching { input.inputStream().copyCoverTo(output, input.size - 1L) }.isFailure)
        assertTrue(output.size() < input.size)
    }

    @Test fun oversizedChunkedJpegLeavesNoPartialFile() {
        val app = RuntimeEnvironment.getApplication()
        val dir = app.getExternalFilesDir(Environment.DIRECTORY_PICTURES) ?: app.filesDir
        MockWebServer().use { server ->
            server.start()
            val client = CoreClient(CoreEndpoint(server.url("/").toString()))
            val data = Buffer().writeByte(0xff).writeByte(0xd8).writeByte(0xff)
            val chunk = ByteArray(64 * 1024)
            repeat(192) { data.write(chunk) }
            server.enqueue(MockResponse().setChunkedBody(data, chunk.size))
            val failure = runCatching { saveImage(app, client, "/api/v1/image", "oversized") }.exceptionOrNull()
            assertTrue(failure is IllegalStateException)
            assertFalse(dir.listFiles().orEmpty().any { it.name.startsWith("oversized_") })
        }
    }

    @Test fun searchSnapshotsRemainFixedAsNewSitesAppendWithoutRecopying() {
        val cards = java.util.Collections.synchronizedList(ArrayList<MediaCard>())
        val snapshots = List(500) { index ->
            cards.add(MediaCard(Mode.TVBOX, index.toString()))
            SearchSnapshot(cards)
        }
        snapshots.forEachIndexed { index, snapshot ->
            assertEquals(index + 1, snapshot.size)
            assertSame(cards[index], snapshot.last())
            assertNull(snapshot.getOrNull(index + 1))
        }
        assertTrue(runCatching { snapshots[0][1] }.exceptionOrNull() is IndexOutOfBoundsException)
    }
}
