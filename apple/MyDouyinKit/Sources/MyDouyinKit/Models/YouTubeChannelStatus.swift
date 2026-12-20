/// Shared by the subscription sidebar, compact avatar strip and channel picker.
/// A nil channel represents the "all subscriptions" button.
public struct YouTubeChannelStatus: Sendable {
    public let isLive: Bool
    public let hasNew: Bool
    public let isSelected: Bool

    public init(channel: CoreMediaCard?, selectedID: String) {
        isLive = channel?.isLive == true || channel?.extra["isLive"]?.boolValue == true
        hasNew = channel?.extra["hasNew"]?.boolValue == true
        isSelected = selectedID.isEmpty ? channel == nil : channel?.authorId == selectedID
    }

    public var accessibilityValue: String {
        switch (isLive, hasNew) {
        case (true, true): "正在直播，有更新"
        case (true, false): "正在直播"
        case (false, true): "有更新"
        case (false, false): ""
        }
    }
}
