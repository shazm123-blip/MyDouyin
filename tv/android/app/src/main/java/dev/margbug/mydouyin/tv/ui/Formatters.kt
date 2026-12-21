package dev.margbug.mydouyin.tv.ui

import java.util.Locale

private const val KIB = 1024L
private const val MIB = 1L shl 20
private const val GIB = 1L shl 30

/** Formats playback or timer duration in seconds as `MM:SS` or `H:MM:SS`. */
fun formatTime(sec: Long): String {
    val s = sec.coerceAtLeast(0)
    val h = s / 3600
    val m = (s % 3600) / 60
    val ss = s % 60
    return if (h > 0) "%d:%02d:%02d".format(h, m, ss) else "%02d:%02d".format(m, ss)
}

/** Formats cache byte counts using binary IEC units (`B`, `KiB`, `MiB`). */
internal fun formatCacheBytes(bytes: Long): String = when {
    bytes < KIB -> "$bytes B"
    bytes < MIB -> String.format(Locale.ROOT, "%.1f KiB", bytes / KIB.toDouble())
    else -> String.format(Locale.ROOT, "%.1f MiB", bytes / MIB.toDouble())
}

/** Formats combined core + cover cache usage for Settings and unit tests. */
internal fun cacheUsageText(coreBytes: Long, coverBytes: Long): String =
    formatCacheBytes(coreBytes + coverBytes)

/** Formats network disk / media file sizes (`KB`, `MB`, `GB`), returning `""` for non-positive sizes. */
internal fun formatFileSize(bytes: Long): String = when {
    bytes <= 0L -> ""
    bytes >= GIB -> String.format(Locale.ROOT, "%.1f GB", bytes / GIB.toDouble())
    bytes >= MIB -> String.format(Locale.ROOT, "%.0f MB", bytes / MIB.toDouble())
    else -> "${bytes / KIB} KB"
}

/** Formats Chinese compact counts (`万` / `亿`). */
internal fun formatCountCN(n: Int): String = formatCountCN(n.toLong())

internal fun formatCountCN(n: Long): String = when {
    n >= 100_000_000L -> String.format(Locale.US, "%.1f亿", n / 100_000_000.0)
    n >= 10_000L -> String.format(Locale.US, "%.1f万", n / 10_000.0)
    else -> n.toString()
}
