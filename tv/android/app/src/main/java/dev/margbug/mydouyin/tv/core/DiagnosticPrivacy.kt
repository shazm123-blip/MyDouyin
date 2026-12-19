package dev.margbug.mydouyin.tv.core

// Apply before recording or truncating. A cookie/header can contain several
// space- or semicolon-separated values, so discard the rest of that line.
private val diagnosticLink = Regex("""(?i)\b(?:https?|wss?)://\S+""")
private val diagnosticHeader = Regex("""(?i)\b(?:(?:proxy-)?authorization|(?:set-)?cookie|bearer)\b[^\r\n]*""")
private val diagnosticValue = Regex(
    """(?i)\b((?:[\w-]*(?:token|signature|password|secret)|api[-_]?key|sign|sig|auth_key|w_rid|[ax][-_]bogus|k|id|(?:session|video|item|media|aweme|episode|watch|play|book|room)[_-]?id|bvid|aid|cid)["']?\s*[:=]\s*)(?:"[^"\r\n]*"|'[^'\r\n]*'|[^\s&;,)"']+)""",
)

internal fun redactDiagnostics(text: String): String {
    val links = diagnosticLink.replace(text, "[链接已隐藏]")
    val headers = diagnosticHeader.replace(links, "[已隐藏]")
    return diagnosticValue.replace(headers) { it.groupValues[1] + "***" }
}
