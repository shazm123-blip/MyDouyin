import Foundation
import MyDouyinActivityShared
#if canImport(ActivityKit) && os(iOS)
import ActivityKit
#endif

/// Manages iOS Dynamic Island / Lock Screen Live Activities with ZERO App Groups.
/// Stores only `Sendable` Activity IDs so Swift 6 strict concurrency never crosses
/// actor boundaries with non-Sendable `Activity` handles.
@MainActor
public final class LiveActivityBridge {
    public static let shared = LiveActivityBridge()

    #if canImport(ActivityKit) && os(iOS)
    private var audioActivityID: String?
    private var downloadActivityID: String?
    private var lastAudioUpdateAt: Date = .distantPast
    private var lastDownloadUpdateAt: Date = .distantPast
    #endif

    private init() {}

    public func updateAudio(
        source: String,
        title: String,
        subtitle: String,
        progress: Double,
        isPlaying: Bool,
        trailingText: String,
        accentHex: UInt32,
        force: Bool = false
    ) {
        #if canImport(ActivityKit) && os(iOS)
        guard ActivityAuthorizationInfo().areActivitiesEnabled else { return }
        let now = Date()
        if !force && now.timeIntervalSince(lastAudioUpdateAt) < 1.5 { return }
        lastAudioUpdateAt = now

        let state = MyDouyinActivityAttributes.ContentState(
            title: title,
            subtitle: subtitle,
            progress: progress,
            isPlaying: isPlaying,
            trailingText: trailingText,
            accentHex: accentHex
        )
        let stale = now.addingTimeInterval(180)
        if let existingID = audioActivityID {
            Task.detached {
                let content = ActivityContent(state: state, staleDate: stale)
                if let act = Activity<MyDouyinActivityAttributes>.activities.first(where: { $0.id == existingID }) {
                    await act.update(content)
                }
            }
        } else {
            let attrs = MyDouyinActivityAttributes(kind: .audio, source: source)
            let content = ActivityContent(state: state, staleDate: stale)
            if let created = try? Activity.request(attributes: attrs, content: content, pushType: nil) {
                audioActivityID = created.id
            }
        }
        #endif
    }

    public func endAudio() {
        #if canImport(ActivityKit) && os(iOS)
        guard let existingID = audioActivityID else { return }
        audioActivityID = nil
        Task.detached {
            if let act = Activity<MyDouyinActivityAttributes>.activities.first(where: { $0.id == existingID }) {
                await act.end(nil, dismissalPolicy: .immediate)
            }
        }
        #endif
    }

    public func updateDownload(
        title: String,
        activeCount: Int,
        progress: Double,
        trailingText: String,
        force: Bool = false
    ) {
        #if canImport(ActivityKit) && os(iOS)
        guard ActivityAuthorizationInfo().areActivitiesEnabled else { return }
        let now = Date()
        if !force && now.timeIntervalSince(lastDownloadUpdateAt) < 1.0 { return }
        lastDownloadUpdateAt = now

        let subtitle = activeCount > 1 ? "正在下载 \(activeCount) 个离线任务" : "离线缓存下载中"
        let state = MyDouyinActivityAttributes.ContentState(
            title: title,
            subtitle: subtitle,
            progress: progress,
            isPlaying: true,
            trailingText: trailingText,
            accentHex: 0x0A84FF
        )
        let stale = now.addingTimeInterval(120)
        if let existingID = downloadActivityID {
            Task.detached {
                let content = ActivityContent(state: state, staleDate: stale)
                if let act = Activity<MyDouyinActivityAttributes>.activities.first(where: { $0.id == existingID }) {
                    await act.update(content)
                }
            }
        } else {
            let attrs = MyDouyinActivityAttributes(kind: .download, source: "bili")
            let content = ActivityContent(state: state, staleDate: stale)
            if let created = try? Activity.request(attributes: attrs, content: content, pushType: nil) {
                downloadActivityID = created.id
            }
        }
        #endif
    }

    public func endDownload(completedTitle: String? = nil) {
        #if canImport(ActivityKit) && os(iOS)
        guard let existingID = downloadActivityID else { return }
        downloadActivityID = nil
        Task.detached {
            guard let act = Activity<MyDouyinActivityAttributes>.activities.first(where: { $0.id == existingID }) else { return }
            if let completedTitle {
                let finalState = MyDouyinActivityAttributes.ContentState(
                    title: completedTitle,
                    subtitle: "离线缓存已完成",
                    progress: 1.0,
                    isPlaying: false,
                    trailingText: "完成",
                    accentHex: 0x30D158
                )
                let content = ActivityContent(state: finalState, staleDate: nil)
                await act.end(content, dismissalPolicy: .after(Date().addingTimeInterval(10)))
            } else {
                await act.end(nil, dismissalPolicy: .immediate)
            }
        }
        #endif
    }
}
