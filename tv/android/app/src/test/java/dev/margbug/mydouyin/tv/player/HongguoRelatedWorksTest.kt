package dev.margbug.mydouyin.tv.player

import dev.margbug.mydouyin.tv.core.Episode
import dev.margbug.mydouyin.tv.core.MediaCard
import dev.margbug.mydouyin.tv.core.Mode
import dev.margbug.mydouyin.tv.core.PlayActions
import dev.margbug.mydouyin.tv.core.PlaySession
import dev.margbug.mydouyin.tv.ui.ShortDrawerTab
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class HongguoRelatedWorksTest {
    private fun hgSession(episodeCount: Int = 3) = PlaySession(
        sessionId = "hg-1",
        source = Mode.HONGGUO,
        id = "7701",
        title = "好一个乖乖女",
        streamUrl = "http://127.0.0.1/hg.m3u8",
        episodes = List(episodeCount) { Episode(index = it, id = "ep-$it", title = "第${it + 1}集") },
        actions = PlayActions(canCollect = true),
    )

    private fun douyinSession() = PlaySession(
        sessionId = "dy-1",
        source = Mode.DOUYIN,
        id = "v1",
        title = "抖音视频",
        streamUrl = "http://127.0.0.1/dy.mp4",
    )

    @Test
    fun hongguoActionDockExposesRelatedWorksWithCountAndDouyinStaysClean() {
        val hgDefault = shortFeedButtons(hgSession(), clean = false, speed = 1f, relatedCount = 0)
        val relatedBtn = hgDefault.firstOrNull { it.action == DockAction.RelatedWorks }
        assertTrue("Hongguo dock must expose 相关作品", relatedBtn != null)
        assertEquals("相关作品", relatedBtn?.text)

        val hgLoaded = shortFeedButtons(hgSession(), clean = false, speed = 1f, relatedCount = 5)
        assertEquals("相关作品 (5)", hgLoaded.first { it.action == DockAction.RelatedWorks }.text)

        val dyDefault = shortFeedButtons(douyinSession(), clean = false, speed = 1f, relatedCount = 0)
        assertFalse("Douyin without related works should not add 相关作品", dyDefault.any { it.action == DockAction.RelatedWorks })
    }

    @Test
    fun hongguoSideDrawerOffersEpisodesRelatedAndCommentsTabs() {
        assertEquals(
            listOf(ShortDrawerTab.EPISODES, ShortDrawerTab.RELATED, ShortDrawerTab.COMMENTS),
            shortDrawerTabs(hgSession(episodeCount = 10), hasCues = false, hasRelated = true),
        )
        assertEquals(
            listOf(ShortDrawerTab.RELATED, ShortDrawerTab.COMMENTS),
            shortDrawerTabs(hgSession(episodeCount = 1), hasCues = false, hasRelated = true),
        )
        assertEquals(
            emptyList<ShortDrawerTab>(),
            shortDrawerTabs(douyinSession(), hasCues = false, hasRelated = false),
        )
    }

    @Test
    fun hongguoSameWorkExcludesUnrelatedRecommends() {
        val season = MediaCard(Mode.HONGGUO, "s2", badge = "第2季", extra = JsonObject(mapOf("adaptationKind" to JsonPrimitive("season"))))
        val sameNovel = MediaCard(Mode.HONGGUO, "v2", badge = "同原著不同版", extra = JsonObject(mapOf("adaptationKind" to JsonPrimitive("same_novel"))))
        val rec = MediaCard(Mode.HONGGUO, "r1", badge = "全80集", extra = JsonObject(mapOf("adaptationKind" to JsonPrimitive("recommend"))))
        val legacyRec = MediaCard(Mode.HONGGUO, "r2", badge = "全60集")

        assertTrue(season.isHongguoSameWork)
        assertTrue(sameNovel.isHongguoSameWork)
        assertFalse(rec.isHongguoSameWork)
        assertFalse(legacyRec.isHongguoSameWork)
    }

    @Test
    fun unifiedLongDrawerExposesEpisodesSeasonsAndCommentsForHongguo() {
        val tabs = drawerTabs(hgSession(episodeCount = 120))
        assertEquals(DrawerTab.EPISODES, tabs[0])
        assertEquals(DrawerTab.SEASONS, tabs[1])
        assertTrue(DrawerTab.COMMENTS in tabs)
        assertEquals("选季", DrawerTab.SEASONS.labelFor(Mode.HONGGUO))
        assertEquals("系列 / 推荐", DrawerTab.SEASONS.labelFor(Mode.RENREN))
    }
}
