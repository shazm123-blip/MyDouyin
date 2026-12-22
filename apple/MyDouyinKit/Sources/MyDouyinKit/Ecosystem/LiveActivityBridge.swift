import Foundation
import MyDouyinActivityShared
#if canImport(ActivityKit) && os(iOS)
import ActivityKit
#endif

/// Single-slot latest-wins coalescer so rapid seek / progress bursts never pile up
/// serial ActivityKit IPC tasks.
@MainActor
final class LatestOpCoalescer<Op: Sendable> {
    private var pending: Op?
    private var worker: Task<Void, Never>?
    private let executor: @Sendable (Op) async -> Void

    init(executor: @escaping @Sendable (Op) async -> Void) {
        self.executor = executor
    }

    func enqueue(_ op: Op) {
        pending = op
        guard worker == nil else { return }
        let exec = executor
        worker = Task { @MainActor [weak self] in
            defer { self?.worker = nil }
            while let self, let next = self.pending {
                self.pending = nil
                await Task.detached { await exec(next) }.value
            }
        }
    }

    func waitUntilIdle() async {
        while let current = worker {
            await current.value
        }
    }
}

/// Manages iOS Dynamic Island / Lock Screen Live Activities with ZERO App Groups.
/// Stores only `Sendable` Activity IDs so Swift 6 strict concurrency never crosses
/// actor boundaries with non-Sendable `Activity` handles.
@MainActor
public final class LiveActivityBridge {
    public static let shared = LiveActivityBridge()

    public var isEnabled: Bool = true {
        didSet {
            if !isEnabled {
                endAudio()
                endDownload(completedTitle: nil)
            }
        }
    }

    #if canImport(ActivityKit) && os(iOS)
    private enum AudioOp: Sendable {
        case update(id: String, state: MyDouyinActivityAttributes.ContentState, staleDate: Date?)
        case end(targetID: String?)
    }

    private enum DownloadOp: Sendable {
        case update(id: String, state: MyDouyinActivityAttributes.ContentState, staleDate: Date?)
        case end(targetID: String?, completedTitle: String?)
    }

    private var audioActivityID: String?
    private var downloadActivityID: String?
    private let audioCoalescer = LatestOpCoalescer<AudioOp> { op in
        switch op {
        case .update(let id, let state, let stale):
            let content = ActivityContent(state: state, staleDate: stale)
            if let act = Activity<MyDouyinActivityAttributes>.activities.first(where: { $0.id == id }) {
                await act.update(content)
            }
        case .end(let targetID):
            for act in Activity<MyDouyinActivityAttributes>.activities where act.attributes.kind == .audio {
                if targetID == nil || act.id == targetID || act.activityState == .active {
                    await act.end(nil, dismissalPolicy: .immediate)
                }
            }
        }
    }
    private let downloadCoalescer = LatestOpCoalescer<DownloadOp> { op in
        switch op {
        case .update(let id, let state, let stale):
            let content = ActivityContent(state: state, staleDate: stale)
            if let act = Activity<MyDouyinActivityAttributes>.activities.first(where: { $0.id == id }) {
                await act.update(content)
            }
        case .end(let targetID, let completedTitle):
            for act in Activity<MyDouyinActivityAttributes>.activities where act.attributes.kind == .download {
                guard targetID == nil || act.id == targetID || act.activityState == .active else { continue }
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
        }
    }
    private var lastAudioUpdateAt: Date = .distantPast
    private var lastDownloadUpdateAt: Date = .distantPast
    private var lastDownloadProgress: Double = -1
    private var lastDownloadActiveCount: Int = -1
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
        timerStartDate: Date? = nil,
        timerEndDate: Date? = nil,
        force: Bool = false
    ) {
        #if canImport(ActivityKit) && os(iOS)
        guard isEnabled, ActivityAuthorizationInfo().areActivitiesEnabled else { return }
        let now = Date()
        if !force && now.timeIntervalSince(lastAudioUpdateAt) < 30.0 { return }
        lastAudioUpdateAt = now

        let state = MyDouyinActivityAttributes.ContentState(
            title: title,
            subtitle: subtitle,
            progress: progress,
            isPlaying: isPlaying,
            trailingText: trailingText,
            accentHex: accentHex,
            timerStartDate: timerStartDate,
            timerEndDate: timerEndDate
        )
        let stale: Date? = (isPlaying && timerEndDate != nil) ? timerEndDate?.addingTimeInterval(30) : now.addingTimeInterval(600)
        // Reconcile against live system activities (handles relaunch and user dismissal).
        let activeAudioIDs = Activity<MyDouyinActivityAttributes>.activities
            .filter { $0.attributes.kind == .audio && $0.activityState == .active }
            .map(\.id)
        if let existingID = audioActivityID, !activeAudioIDs.contains(existingID) {
            audioActivityID = nil
        }
        if audioActivityID == nil, let adopted = activeAudioIDs.first {
            audioActivityID = adopted
        }

        if let existingID = audioActivityID {
            audioCoalescer.enqueue(.update(id: existingID, state: state, staleDate: stale))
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
        let targetID = audioActivityID
        audioActivityID = nil
        audioCoalescer.enqueue(.end(targetID: targetID))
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
        guard isEnabled, ActivityAuthorizationInfo().areActivitiesEnabled else { return }
        let now = Date()
        if !force &&
            now.timeIntervalSince(lastDownloadUpdateAt) < 4.0 &&
            abs(progress - lastDownloadProgress) < 0.05 &&
            activeCount == lastDownloadActiveCount {
            return
        }
        lastDownloadUpdateAt = now
        lastDownloadProgress = progress
        lastDownloadActiveCount = activeCount

        let subtitle = activeCount > 1 ? "正在下载 \(activeCount) 个离线任务" : "离线缓存下载中"
        let state = MyDouyinActivityAttributes.ContentState(
            title: title,
            subtitle: subtitle,
            progress: progress,
            isPlaying: true,
            trailingText: trailingText,
            accentHex: 0x5EB6FF
        )
        let stale = now.addingTimeInterval(120)
        let activeDownloadIDs = Activity<MyDouyinActivityAttributes>.activities
            .filter { $0.attributes.kind == .download && $0.activityState == .active }
            .map(\.id)
        if let existingID = downloadActivityID, !activeDownloadIDs.contains(existingID) {
            downloadActivityID = nil
        }
        if downloadActivityID == nil, let adopted = activeDownloadIDs.first {
            downloadActivityID = adopted
        }

        if let existingID = downloadActivityID {
            downloadCoalescer.enqueue(.update(id: existingID, state: state, staleDate: stale))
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
        let targetID = downloadActivityID
        downloadActivityID = nil
        downloadCoalescer.enqueue(.end(targetID: targetID, completedTitle: completedTitle))
        #endif
    }
}
