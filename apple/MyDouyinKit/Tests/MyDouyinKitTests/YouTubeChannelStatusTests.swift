import Testing
import MyDouyinKit

struct YouTubeChannelStatusTests {
    @Test func subscriptionStates() {
        for (live, updated, spoken) in [
            (false, false, ""), (true, false, "正在直播"),
            (false, true, "有更新"), (true, true, "正在直播，有更新")
        ] {
            let card = CoreMediaCard(source: "youtube", id: "user:one", authorId: "one",
                                     extra: ["isLive": .bool(live), "hasNew": .bool(updated)])
            for selectedID in ["", "one", "other"] {
                let state = YouTubeChannelStatus(channel: card, selectedID: selectedID)
                #expect(state.isLive == live)
                #expect(state.hasNew == updated)
                #expect(state.accessibilityValue == spoken)
                #expect(state.isSelected == (selectedID == "one"))
            }
        }
    }

    @Test func topLevelLiveFlagAndAllSubscriptions() {
        var card = CoreMediaCard(source: "youtube", id: "user:one", authorId: "one")
        card.isLive = true
        #expect(YouTubeChannelStatus(channel: card, selectedID: "").accessibilityValue == "正在直播")
        let all = YouTubeChannelStatus(channel: nil, selectedID: "")
        #expect(all.isSelected)
        #expect(all.accessibilityValue.isEmpty)
        #expect(!YouTubeChannelStatus(channel: nil, selectedID: "one").isSelected)
    }
}
