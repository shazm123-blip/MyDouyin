import Foundation

public struct HandoffPayload: Sendable, Hashable {
    public enum Kind: String, Sendable {
        case watch = "dev.margbug.mydouyin.watch"
        case read = "dev.margbug.mydouyin.read"
        case listen = "dev.margbug.mydouyin.listen"
    }

    public let kind: Kind
    public let source: String
    public let id: String
    public let title: String
    public let episodeIndex: Int
    public let positionSec: Int
    public let itemId: String
    public let paragraphIndex: Int

    public init(
        kind: Kind,
        source: String,
        id: String,
        title: String,
        episodeIndex: Int = 0,
        positionSec: Int = 0,
        itemId: String = "",
        paragraphIndex: Int = 0
    ) {
        self.kind = kind
        self.source = source
        self.id = id
        self.title = title
        self.episodeIndex = episodeIndex
        self.positionSec = positionSec
        self.itemId = itemId
        self.paragraphIndex = paragraphIndex
    }
}

/// Manages NSUserActivity Handoff across Mac, iPad, and iPhone (works natively with free Apple IDs).
@MainActor
public final class HandoffCoordinator {
    public static let shared = HandoffCoordinator()
    private var currentActivity: NSUserActivity?

    private init() {}

    public func publish(_ payload: HandoffPayload) {
        currentActivity?.invalidate()
        let activity = NSUserActivity(activityType: payload.kind.rawValue)
        activity.title = payload.title
        activity.isEligibleForHandoff = true
        activity.userInfo = [
            "source": payload.source,
            "id": payload.id,
            "title": payload.title,
            "episodeIndex": payload.episodeIndex,
            "positionSec": payload.positionSec,
            "itemId": payload.itemId,
            "paragraphIndex": payload.paragraphIndex,
        ]
        activity.becomeCurrent()
        currentActivity = activity
    }

    public func clear() {
        currentActivity?.invalidate()
        currentActivity = nil
    }

    public nonisolated static func parse(_ activity: NSUserActivity) -> HandoffPayload? {
        guard let kind = HandoffPayload.Kind(rawValue: activity.activityType),
              let info = activity.userInfo,
              let source = info["source"] as? String,
              let id = info["id"] as? String,
              !source.isEmpty, !id.isEmpty else {
            return nil
        }
        return HandoffPayload(
            kind: kind,
            source: source,
            id: id,
            title: (info["title"] as? String) ?? activity.title ?? "",
            episodeIndex: (info["episodeIndex"] as? Int) ?? 0,
            positionSec: (info["positionSec"] as? Int) ?? 0,
            itemId: (info["itemId"] as? String) ?? "",
            paragraphIndex: (info["paragraphIndex"] as? Int) ?? 0
        )
    }
}
