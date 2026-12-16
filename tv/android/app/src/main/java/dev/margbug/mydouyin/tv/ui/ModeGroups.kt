package dev.margbug.mydouyin.tv.ui

import dev.margbug.mydouyin.tv.core.Mode
import dev.margbug.mydouyin.tv.core.ModeInfo

/**
 * Pure 6-mode Android TV grouping (flat 1-to-1 groups aligned with Mode.TV_PROFILE_MODES).
 */
enum class ModeGroup(
    val groupId: String,
    val title: String,
    val modes: List<Mode>,
) {
    BILI("bili", "哔哩哔哩", listOf(Mode.BILI)),
    YOUTUBE("youtube", "YouTube", listOf(Mode.YOUTUBE)),
    TVBOX("tvbox", "TVBox 影视", listOf(Mode.TVBOX)),
    RENREN("renren", "人人视频", listOf(Mode.RENREN)),
    DONGPIAN("dongpian", "懂片帝", listOf(Mode.DONGPIAN)),
    HONGGUO("hongguo", "红果短剧", listOf(Mode.HONGGUO));

    val isMulti: Boolean get() = modes.size > 1

    fun isMulti(modeInfos: List<ModeInfo>): Boolean = modes(modeInfos).size > 1

    fun modes(modeInfos: List<ModeInfo>): List<Mode> = modes

    fun visibleModes(hidden: Set<Mode> = emptySet(), modeInfos: List<ModeInfo> = emptyList()): List<Mode> =
        if (hidden.isEmpty()) modes else modes.filter { it !in hidden }

    fun siblingsOf(mode: Mode, hidden: Set<Mode> = emptySet(), modeInfos: List<ModeInfo> = emptyList()): List<Mode> =
        visibleModes(hidden, modeInfos).filter { it != mode }

    fun siblingOf(mode: Mode, hidden: Set<Mode> = emptySet(), modeInfos: List<ModeInfo> = emptyList()): Mode? = null

    companion object {
        private val byMode: Map<Mode, ModeGroup> = entries.associateBy { it.modes.first() }

        fun fromGroupId(raw: String): ModeGroup = when (raw.trim().lowercase()) {
            "bili", "video_community" -> BILI
            "youtube" -> YOUTUBE
            "tvbox", "vod_drama" -> TVBOX
            "renren" -> RENREN
            "dongpian" -> DONGPIAN
            "hongguo" -> HONGGUO
            else -> BILI
        }

        fun of(mode: Mode, modeInfos: List<ModeInfo> = emptyList()): ModeGroup =
            byMode[mode] ?: BILI

        fun visibleGroups(hidden: Set<Mode> = emptySet(), modeInfos: List<ModeInfo> = emptyList()): List<ModeGroup> =
            if (hidden.isEmpty()) entries else entries.filter { it.visibleModes(hidden, modeInfos).isNotEmpty() }

        fun allModes(modeInfos: List<ModeInfo> = emptyList()): List<Mode> = Mode.TV_PROFILE_MODES

        fun visibleModes(hidden: Set<Mode> = emptySet(), modeInfos: List<ModeInfo> = emptyList()): List<Mode> =
            if (hidden.isEmpty()) Mode.TV_PROFILE_MODES else Mode.TV_PROFILE_MODES.filter { it !in hidden }
    }
}

/** Tracks the last-used [Mode] within each [ModeGroup] for API compatibility. */
data class ModeGroupMemory(private val lastByGroup: Map<ModeGroup, Mode> = emptyMap()) {
    fun remember(mode: Mode, modeInfos: List<ModeInfo> = emptyList()): ModeGroupMemory =
        ModeGroupMemory(lastByGroup + (ModeGroup.of(mode, modeInfos) to mode))

    fun primaryMode(
        group: ModeGroup,
        current: Mode,
        hidden: Set<Mode> = emptySet(),
        modeInfos: List<ModeInfo> = emptyList(),
    ): Mode {
        val visible = group.visibleModes(hidden, modeInfos)
        if (visible.isEmpty()) return group.modes.first()
        if (current in visible) return current
        return lastByGroup[group]?.takeIf { it in visible } ?: visible.first()
    }

    fun encode(): String = lastByGroup.entries.joinToString(",") { "${it.key.groupId}=${it.value.id}" }

    companion object {
        fun decode(raw: String?): ModeGroupMemory {
            if (raw.isNullOrBlank()) return ModeGroupMemory()
            val out = LinkedHashMap<ModeGroup, Mode>()
            for (part in raw.split(',')) {
                val sep = part.indexOf('=')
                if (sep <= 0) continue
                val group = ModeGroup.fromGroupId(part.substring(0, sep))
                val mode = Mode.fromId(part.substring(sep + 1)) ?: continue
                if (mode in group.modes) out[group] = mode
            }
            return ModeGroupMemory(out)
        }
    }
}
