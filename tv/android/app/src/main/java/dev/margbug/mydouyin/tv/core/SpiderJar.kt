package dev.margbug.mydouyin.tv.core

import java.io.DataInputStream
import java.io.File
import java.io.FileOutputStream
import java.nio.file.Files
import java.nio.file.attribute.BasicFileAttributes
import java.security.MessageDigest
import java.util.Collections
import java.util.concurrent.TimeUnit
import java.util.concurrent.atomic.AtomicInteger
import java.util.zip.CRC32
import java.util.zip.ZipFile
import okhttp3.HttpUrl
import okhttp3.HttpUrl.Companion.toHttpUrlOrNull
import okhttp3.OkHttpClient
import okhttp3.Request
import okio.ByteString.Companion.toByteString

internal class SpiderTrustException : SecurityException("Untrusted TVBox JAR")

/** Trust comes only from the APK, never from the subscription or the download. */
internal class SpiderPins(lines: Sequence<String>) {
    private val digests = buildMap {
        for (raw in lines) {
            val line = raw.trim()
            if (line.isEmpty() || line.startsWith('#')) continue
            val digest = line.substringBefore(' ').lowercase()
            val url = parseUrl(line.substringAfter(' ', "").trim())
            require(digest.matches(Regex("[0-9a-f]{64}")) && url !in this)
            put(url, digest)
        }
    }

    private fun parseUrl(value: String): HttpUrl {
        val url = value.toHttpUrlOrNull() ?: throw SpiderTrustException()
        if (!url.isHttps || url.username.isNotEmpty() || url.password.isNotEmpty() ||
            url.fragment != null || ';' in value || url.toString() != value
        ) throw SpiderTrustException()
        return url
    }

    fun resolve(value: String): Pair<HttpUrl, String> {
        val url = parseUrl(value)
        return url to (digests[url] ?: throw SpiderTrustException())
    }
}

/** Go resolves subscription-relative paths before sending the companion RPC. */
internal class SpiderJar(
    private val directory: File,
    private val pins: SpiderPins,
    transport: OkHttpClient = sharedTransport,
) {
    // Require the pinned final URL. Never let a redirect change the origin or scheme.
    internal val client = transport.newBuilder()
        .followRedirects(false)
        .followSslRedirects(false)
        .connectTimeout(10, TimeUnit.SECONDS)
        .readTimeout(25, TimeUnit.SECONDS)
        .callTimeout(30, TimeUnit.SECONDS)
        .build()
    private val locks = Array(16) { Any() }
    private val publish = Any()
    internal val validationCount = AtomicInteger(0)

    fun load(ref: String): File {
        val parts = ref.split(';')
        val (url, sha256) = pins.resolve(parts.first().trim())
        // Retain TVBox's optional legacy integrity check, never as a trust anchor.
        val md5 = when {
            parts.size == 1 -> null
            parts.size == 3 && parts[1].equals("md5", true) &&
                parts[2].matches(Regex("[a-fA-F0-9]{32}")) -> parts[2].lowercase()
            else -> throw SpiderTrustException()
        }
        val name = sha256 + ".jar"
        val target = File(directory, name)
        synchronized(locks[name.hashCode() and 15]) {
            check(directory.isDirectory || directory.mkdirs() || directory.isDirectory)
            if (target.isFile && !target.canWrite() && target.length() in 1..MAX_JAR) {
                val key = validatedKey(target, sha256, md5)
                if (key != null && isValidated(key)) return target
                if (runCatching { validate(target, sha256, md5) }.isSuccess) {
                    key?.let(::markValidated)
                    return target
                }
            }
            val tmp = File.createTempFile("download-", ".tmp", directory)
            try {
                client.newCall(
                    Request.Builder()
                        .url(url)
                        .header("User-Agent", "Mozilla/5.0 (Linux; Android 14; TV) AppleWebKit/537.36")
                        .build(),
                ).execute().use { response ->
                    if (response.isRedirect) throw SpiderTrustException()
                    check(response.isSuccessful)
                    val body = checkNotNull(response.body)
                    require(body.contentLength() <= MAX_JAR)
                    FileOutputStream(tmp).use { out ->
                        // Android 14 requires the file to be read-only before any DEX bytes are written.
                        check(tmp.setReadOnly())
                        val input = body.byteStream()
                        val buffer = ByteArray(32 * 1024)
                        var size = 0L
                        while (true) {
                            check(!Thread.currentThread().isInterrupted)
                            val n = input.read(buffer)
                            if (n == -1) break
                            size += n
                            require(size <= MAX_JAR)
                            out.write(buffer, 0, n)
                        }
                    }
                }
                validate(tmp, sha256, md5)
                synchronized(publish) {
                    check(!Thread.currentThread().isInterrupted)
                    var remaining = MAX_CACHE - tmp.length()
                    val others = directory.listFiles().orEmpty().filter { it != target && it.extension == "jar" }
                    for (old in others.sortedByDescending { it.lastModified() }) {
                        if (old.length() <= remaining) remaining -= old.length() else check(old.delete())
                    }
                    check(tmp.renameTo(target))
                }
                validatedKey(target, sha256, md5)?.let(::markValidated)
                return target
            } finally {
                tmp.delete()
            }
        }
    }

    private fun validate(file: File, sha256: String, md5: String?) {
        validationCount.incrementAndGet()
        val buffer = ByteArray(32 * 1024)
        val hash = MessageDigest.getInstance("SHA-256")
        val legacy = md5?.let { MessageDigest.getInstance("MD5") }
        file.inputStream().use { input ->
            while (true) {
                check(!Thread.currentThread().isInterrupted)
                val n = input.read(buffer)
                if (n == -1) break
                hash.update(buffer, 0, n)
                legacy?.update(buffer, 0, n)
            }
        }
        if (hash.digest().toByteString().hex() != sha256 ||
            (legacy != null && legacy.digest().toByteString().hex() != md5)
        ) throw SpiderTrustException()
        ZipFile(file).use { zip ->
            var total = 0L
            var primary = false
            for (entry in zip.entries()) {
                val path = entry.name
                require(!path.startsWith('/') && '\\' !in path && ".." !in path.split('/'))
                require(entry.size in 0..MAX_DEX)
                total += entry.size
                require(total <= MAX_DEX)
                if (!path.matches(DEX_NAME)) continue
                if (path == "classes.dex") {
                    require(!primary)
                    primary = true
                }
                val crc = CRC32()
                DataInputStream(zip.getInputStream(entry)).use { input ->
                    val magic = ByteArray(DEX_MAGIC.size)
                    input.readFully(magic)
                    require(entry.size >= 112 && magic.contentEquals(DEX_MAGIC))
                    crc.update(magic)
                    var bytes = magic.size.toLong()
                    while (true) {
                        check(!Thread.currentThread().isInterrupted)
                        val n = input.read(buffer)
                        if (n == -1) break
                        bytes += n
                        require(bytes <= entry.size)
                        crc.update(buffer, 0, n)
                    }
                    require(bytes == entry.size && crc.value == entry.crc)
                }
            }
            require(primary) { "missing classes.dex" }
        }
    }

    private data class ValidatedJarKey(
        val canonicalPath: String,
        val length: Long,
        val lastModifiedNanos: Long,
        val fileKey: Any?,
        val expectedSha256: String,
        val expectedMd5: String?,
    )

    internal companion object {
        const val MAX_JAR = 32L * 1024 * 1024
        const val MAX_DEX = 96L * 1024 * 1024
        const val MAX_CACHE = 96L * 1024 * 1024
        private const val MAX_VALIDATED_ENTRIES = 64
        val DEX_MAGIC = "dex\n".toByteArray()
        val DEX_NAME = Regex("classes[0-9]*\\.dex")

        /** Shared singleton OkHttpClient so SpiderJar instances reuse one connection pool and dispatcher. */
        val sharedTransport: OkHttpClient by lazy { OkHttpClient() }

        private val validatedJars: MutableMap<ValidatedJarKey, Unit> = Collections.synchronizedMap(
            object : LinkedHashMap<ValidatedJarKey, Unit>(32, 0.75f, true) {
                override fun removeEldestEntry(eldest: MutableMap.MutableEntry<ValidatedJarKey, Unit>?): Boolean =
                    size > MAX_VALIDATED_ENTRIES
            },
        )

        private fun validatedKey(file: File, sha256: String, md5: String?): ValidatedJarKey? = runCatching {
            val canonical = file.canonicalPath
            val attrs = runCatching { Files.readAttributes(file.toPath(), BasicFileAttributes::class.java) }.getOrNull()
            val length = attrs?.size() ?: file.length()
            val modifiedNanos = attrs?.lastModifiedTime()?.to(TimeUnit.NANOSECONDS) ?: (file.lastModified() * 1_000_000L)
            ValidatedJarKey(
                canonicalPath = canonical,
                length = length,
                lastModifiedNanos = modifiedNanos,
                fileKey = attrs?.fileKey(),
                expectedSha256 = sha256,
                expectedMd5 = md5,
            )
        }.getOrNull()

        private fun isValidated(key: ValidatedJarKey): Boolean = synchronized(validatedJars) {
            validatedJars.containsKey(key)
        }

        private fun markValidated(key: ValidatedJarKey) {
            synchronized(validatedJars) {
                validatedJars[key] = Unit
            }
        }

        internal fun clearValidatedCache() {
            synchronized(validatedJars) {
                validatedJars.clear()
            }
        }
    }
}
