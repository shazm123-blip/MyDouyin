package dev.margbug.mydouyin.tv.ui

import androidx.activity.ComponentActivity
import androidx.compose.foundation.layout.Column
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.ui.Modifier
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.compositeOver
import androidx.compose.ui.graphics.luminance
import androidx.compose.ui.semantics.SemanticsProperties
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.assertIsFocused
import androidx.compose.ui.test.junit4.v2.createAndroidComposeRule
import androidx.compose.ui.test.onNodeWithContentDescription
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.unit.sp
import dev.margbug.mydouyin.tv.core.Aspect
import dev.margbug.mydouyin.tv.core.Comment
import dev.margbug.mydouyin.tv.core.CommentReply
import dev.margbug.mydouyin.tv.core.MediaCard
import dev.margbug.mydouyin.tv.core.Mode
import dev.margbug.mydouyin.tv.core.ModeInfo
import dev.margbug.mydouyin.tv.player.CommentRow
import dev.margbug.mydouyin.tv.ui.designsystem.PorcelainLightTokens
import dev.margbug.mydouyin.tv.ui.theme.DarkTvPalette
import dev.margbug.mydouyin.tv.ui.theme.LightTvPalette
import dev.margbug.mydouyin.tv.ui.theme.MyDouyinTvTheme
import dev.margbug.mydouyin.tv.ui.theme.TvType
import kotlin.math.max
import kotlin.math.min
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config

@RunWith(RobolectricTestRunner::class)
@Config(sdk = [28], qualifiers = "w960dp-h540dp-land-television-xhdpi")
class Wave3AndroidTvTest {

    @get:Rule
    val compose = createAndroidComposeRule<ComponentActivity>()

    private fun contrastRatio(fg: Color, bg: Color): Double {
        val composited = if (fg.alpha < 1f) fg.compositeOver(bg) else fg
        val l1 = composited.luminance().toDouble()
        val l2 = bg.luminance().toDouble()
        return (max(l1, l2) + 0.05) / (min(l1, l2) + 0.05)
    }

    @Test
    fun porcelainLightStatusTokensAndFocusedSecondaryTextClearWcagAA() {
        assertEquals(Color(0xFF146C32), PorcelainLightTokens.positive)
        assertEquals(Color(0xFFB45309), PorcelainLightTokens.warning)
        assertEquals(Color(0xFF9A4D00), PorcelainLightTokens.scoreGold)

        val positiveOnElevated = contrastRatio(PorcelainLightTokens.positive, PorcelainLightTokens.surfaceElevated)
        val scoreOnCanvas = contrastRatio(PorcelainLightTokens.scoreGold, PorcelainLightTokens.canvas)
        assertTrue("positive on surfaceElevated must clear 4.5:1 (got $positiveOnElevated)", positiveOnElevated >= 4.5)
        assertTrue("scoreGold on canvas must clear 4.5:1 (got $scoreOnCanvas)", scoreOnCanvas >= 4.5)

        val positiveOnWhite = contrastRatio(PorcelainLightTokens.positive, Color.White)
        val warningOnWhite = contrastRatio(PorcelainLightTokens.warning, Color.White)
        assertTrue("positive on white must clear 4.5:1 (got $positiveOnWhite)", positiveOnWhite >= 4.5)
        assertTrue("warning on white must clear 4.5:1 (got $warningOnWhite)", warningOnWhite >= 4.5)

        val positiveOnSurface = contrastRatio(PorcelainLightTokens.positive, PorcelainLightTokens.surface)
        val warningOnSurface = contrastRatio(PorcelainLightTokens.warning, PorcelainLightTokens.surface)
        assertTrue("positive on surface must clear 4.5:1 (got $positiveOnSurface)", positiveOnSurface >= 4.5)
        assertTrue("warning on surface must clear 4.5:1 (got $warningOnSurface)", warningOnSurface >= 4.5)

        val positiveOnCanvas = contrastRatio(PorcelainLightTokens.positive, PorcelainLightTokens.canvas)
        val warningOnCanvas = contrastRatio(PorcelainLightTokens.warning, PorcelainLightTokens.canvas)
        assertTrue("positive on canvas must clear 4.5:1 (got $positiveOnCanvas)", positiveOnCanvas >= 4.5)
        assertTrue("warning on canvas must clear 4.5:1 (got $warningOnCanvas)", warningOnCanvas >= 4.5)

        val lightFocusedSecondary = contrastRatio(
            LightTvPalette.focusText.copy(alpha = 0.80f),
            LightTvPalette.focusFill,
        )
        assertTrue("Light focused secondary text at 0.80f must clear 5.1:1 (got $lightFocusedSecondary)", lightFocusedSecondary >= 5.1)

        val darkFocusedStatus = contrastRatio(DarkTvPalette.focusText, DarkTvPalette.focusFill)
        val lightFocusedStatus = contrastRatio(LightTvPalette.focusText, LightTvPalette.focusFill)
        assertTrue("Dark focused status text must clear 4.5:1 (got $darkFocusedStatus)", darkFocusedStatus >= 4.5)
        assertTrue("Light focused status text must clear 4.5:1 (got $lightFocusedStatus)", lightFocusedStatus >= 4.5)
    }

    @Test
    fun tvTypographyLabelSmallMeets10FootMinimum14Sp() {
        assertEquals(14.sp, TvType.labelSmall.fontSize)
    }

    @Test
    fun mediaCardViewPublishesMergedTalkBackContentDescription() {
        val vod = MediaCard(
            source = Mode.BILI,
            id = "BV1wave3",
            title = "三体动画解说",
            author = "科幻电台",
            subtitle = "10万播放",
            progressSec = 450,
            durationSec = 1000,
        )
        val live = MediaCard(
            source = Mode.BILI,
            id = "live:99",
            title = "深夜电台直播",
            author = "主播甲",
            isLive = true,
        )
        val expectedVod = mediaCardContentDescription(vod)
        val expectedLive = mediaCardContentDescription(live)
        assertTrue(expectedVod.contains("三体动画解说"))
        assertTrue(expectedVod.contains("科幻电台"))
        assertTrue(expectedVod.contains("已观看 45%"))
        assertTrue(expectedLive.contains("深夜电台直播"))
        assertTrue(expectedLive.contains("直播中"))

        compose.setContent {
            MyDouyinTvTheme(Color(0xFFFB7299), darkTheme = true) {
                CompositionLocalProvider(LocalIsTv provides true) {
                    Column {
                        MediaCardView(card = vod, aspect = Aspect.LANDSCAPE, onClick = {})
                        MediaCardView(card = live, aspect = Aspect.LANDSCAPE, onClick = {})
                    }
                }
            }
        }

        val vodNode = compose.onNodeWithContentDescription(expectedVod).assertExists().fetchSemanticsNode()
        assertEquals(listOf(expectedVod), vodNode.config[SemanticsProperties.ContentDescription])
        compose.onNodeWithContentDescription(expectedLive).assertExists()
    }

    @Test
    fun tvCommentRowRendersInlineTextRepliesAndTogglesExpandedRepliesOnOkClick() {
        val comment = Comment(
            id = "c-wave3",
            author = "沙发观众",
            text = "这一段配乐绝了",
            timeText = "刚刚",
            likeCount = 42,
            replyCount = 3,
            replies = listOf(
                CommentReply(author = "路人甲", text = "同感，循环十遍了"),
                CommentReply(author = "路人乙", text = "请问片尾曲叫什么？"),
                CommentReply(author = "UP主", text = "片尾曲是原创配乐", replyTo = "路人乙"),
            ),
        )
        compose.setContent {
            MyDouyinTvTheme(Color(0xFFFB7299), darkTheme = false) {
                CommentRow(c = comment)
            }
        }

        // Default collapsed state renders first 2 text-only replies inline and hides the 3rd until OK click.
        compose.onNodeWithText("路人甲：同感，循环十遍了").assertIsDisplayed()
        compose.onNodeWithText("路人乙：请问片尾曲叫什么？").assertIsDisplayed()
        compose.onNodeWithText("UP主 ▸ 路人乙：片尾曲是原创配乐").assertDoesNotExist()
        compose.onNodeWithText("展开全部 3 条回复", substring = true).assertIsDisplayed()

        // OK / click toggles expanded replies, revealing the 3rd reply.
        compose.onNodeWithText("这一段配乐绝了").performClick()
        compose.onNodeWithText("UP主 ▸ 路人乙：片尾曲是原创配乐").assertIsDisplayed()
        compose.onNodeWithText("收起回复", substring = true).assertIsDisplayed()

        // Second click collapses back to the 2-reply preview.
        compose.onNodeWithText("这一段配乐绝了").performClick()
        compose.onNodeWithText("UP主 ▸ 路人乙：片尾曲是原创配乐").assertDoesNotExist()
        compose.onNodeWithText("路人甲：同感，循环十遍了").assertIsDisplayed()
    }

    @Test
    fun platformEntryCardRendersSignedInStatusAndAcceptsFocusInLightTheme() {
        val focus = FocusRequester()
        compose.setContent {
            MyDouyinTvTheme(Color(0xFFFB7299), darkTheme = false) {
                PlatformEntryCard(
                    mode = Mode.BILI,
                    info = ModeInfo(Mode.BILI, name = "MyBili", label = "哔哩哔哩", signedIn = true),
                    apiBaseUrl = null,
                    label = "哔哩哔哩",
                    subtitle = "已登录",
                    onFocused = {},
                    onClick = {},
                    modifier = Modifier.focusRequester(focus),
                )
            }
        }

        compose.runOnIdle { focus.requestFocus() }
        compose.onNodeWithText("哔哩哔哩").assertIsDisplayed()
        compose.onNodeWithText("已登录").assertIsDisplayed()
        compose.onNodeWithText("哔哩哔哩").assertIsFocused()
    }
}
