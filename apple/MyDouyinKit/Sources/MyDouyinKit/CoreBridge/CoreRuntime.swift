import CFNetwork
import Foundation
#if os(macOS)
import SystemConfiguration
#endif
#if canImport(UIKit)
import UIKit
#endif
#if canImport(MyDouyinCore)
import MyDouyinCore
#endif

public enum CoreRuntimeState: Sendable, Equatable {
    case stopped
    case running(CoreEndpoint)
    case unavailable
    case failed(String)

    public var endpoint: CoreEndpoint? {
        if case .running(let ep) = self { return ep }
        return nil
    }
}

/// Manages the embedded Go Core (`MyDouyinCore.xcframework`) across macOS 15+, iPadOS 18+, and iOS 18+.
/// Strictly configures the 5-mode Apple profile with `disablePlugins = true` and `disableWebView = true`.
public actor CoreRuntime {
    public static let shared = CoreRuntime()

    private let externalEndpoint: CoreEndpoint?
    public private(set) var state: CoreRuntimeState = .stopped
    private var resumeTask: Task<CoreRuntimeState, Never>?
    private var memoryWarningObserver: (any NSObjectProtocol)?
    #if os(macOS)
    private var memoryPressureSource: DispatchSourceMemoryPressure?
    #endif

    public init(externalEndpoint: CoreEndpoint? = nil) {
        self.externalEndpoint = externalEndpoint
    }

    private let cgoQueue = DispatchQueue(label: "dev.margbug.mydouyin.core-cgo", qos: .userInitiated)

    private func runOffCooperativePool<T: Sendable>(_ work: @escaping @Sendable () -> T) async -> T {
        await withCheckedContinuation { continuation in
            cgoQueue.async {
                continuation.resume(returning: work())
            }
        }
    }

    @discardableResult
    public func start() async -> CoreRuntimeState {
        if case .running = state { return state }
        if let externalEndpoint {
            state = .running(externalEndpoint)
            await ImagePipeline.shared.configure(endpoint: externalEndpoint)
            return state
        }
        #if canImport(MyDouyinCore)
        do {
            let paths = try Self.directories()
            let config = await Self.startConfig()
            let configJSON = String(decoding: try CoreJSON.encoder().encode(config), as: UTF8.self)
            let infoJSON: String? = await runOffCooperativePool {
                let raw = paths.data.withCString { dataPtr in
                    paths.cache.withCString { cachePtr in
                        configJSON.withCString { cfgPtr in
                            MyDouyinCoreStart(dataPtr, cachePtr, cfgPtr)
                        }
                    }
                }
                guard let raw else { return nil }
                let text = String(cString: raw)
                MyDouyinCoreFreeString(raw)
                return text
            }
            guard let infoJSON else {
                state = .failed("Go 内核未返回启动信息")
                return state
            }
            let endpoint = try CoreJSON.decoder().decode(CoreEndpoint.self, from: Data(infoJSON.utf8))
            if !endpoint.error.isEmpty {
                state = .failed(endpoint.error)
            } else {
                state = .running(endpoint)
                await ImagePipeline.shared.configure(endpoint: endpoint, embedded: true)
                observeMemoryPressure()
            }
        } catch {
            state = .failed(error.localizedDescription)
        }
        return state
        #else
        state = .unavailable
        return state
        #endif
    }

    public func stop() async {
        if let observer = memoryWarningObserver {
            NotificationCenter.default.removeObserver(observer)
            memoryWarningObserver = nil
        }
        #if os(macOS)
        if let source = memoryPressureSource {
            source.cancel()
            memoryPressureSource = nil
        }
        #endif
        guard case .running = state else { return }
        #if canImport(MyDouyinCore)
        if externalEndpoint == nil {
            await runOffCooperativePool {
                MyDouyinCoreStop()
            }
        }
        #endif
        state = .stopped
        await ImagePipeline.shared.configure(endpoint: nil)
    }

    /// Triggers Go Core cache eviction & OS memory release (called on background / memory warning).
    public func trim(level: Int = 15) async {
        guard !Task.isCancelled, case .running = state, externalEndpoint == nil else { return }
        #if canImport(MyDouyinCore)
        let clamped = Int32(clamping: level)
        await runOffCooperativePool {
            MyDouyinCoreTrim(clamped)
        }
        #endif
    }

    /// Drops idle loopback and upstream sockets before OS background suspension.
    public func suspend() async {
        guard !Task.isCancelled, case .running = state, externalEndpoint == nil else { return }
        #if canImport(MyDouyinCore)
        await runOffCooperativePool {
            MyDouyinCoreSuspend()
        }
        #endif
    }

    /// Probes and, if needed, rebinds the Go core's API and loopback media proxy
    /// listeners after OS background suspension or network switches.
    @discardableResult
    public func resume() async -> CoreRuntimeState {
        if let existing = resumeTask {
            return await existing.value
        }
        let task = Task { await self.performResume() }
        resumeTask = task
        let result = await task.value
        resumeTask = nil
        return result
    }

    private func performResume() async -> CoreRuntimeState {
        if let externalEndpoint {
            state = .running(externalEndpoint)
            await ImagePipeline.shared.configure(endpoint: externalEndpoint)
            return state
        }
        #if canImport(MyDouyinCore)
        if case .stopped = state {
            return await start()
        }
        let infoJSON: String? = await withCheckedContinuation { continuation in
            DispatchQueue.global(qos: .userInitiated).async {
                guard let raw = MyDouyinCoreResume() else {
                    continuation.resume(returning: nil)
                    return
                }
                let text = String(cString: raw)
                MyDouyinCoreFreeString(raw)
                continuation.resume(returning: text)
            }
        }
        guard let infoJSON else {
            state = .failed("Go 内核未返回恢复信息")
            return state
        }
        do {
            let endpoint = try CoreJSON.decoder().decode(CoreEndpoint.self, from: Data(infoJSON.utf8))
            if !endpoint.error.isEmpty {
                state = .failed(endpoint.error)
            } else {
                state = .running(endpoint)
                await ImagePipeline.shared.configure(endpoint: endpoint, embedded: true)
            }
        } catch {
            state = .failed(error.localizedDescription)
        }
        return state
        #else
        state = .unavailable
        return state
        #endif
    }

    private func observeMemoryPressure() {
        #if canImport(UIKit)
        guard memoryWarningObserver == nil else { return }
        memoryWarningObserver = NotificationCenter.default.addObserver(
            forName: UIApplication.didReceiveMemoryWarningNotification,
            object: nil,
            queue: nil
        ) { [weak self] _ in
            // AppStore owns ImagePipeline.clearMemory() on memory pressure; avoid duplicate clears.
            Task {
                await FanqieAlignmentCache.shared.clearMemory()
                await self?.trim(level: 15)
            }
        }
        #elseif os(macOS)
        guard memoryPressureSource == nil else { return }
        let source = DispatchSource.makeMemoryPressureSource(eventMask: [.warning, .critical], queue: .global(qos: .utility))
        source.setEventHandler { [weak self] in
            // AppStore owns ImagePipeline.clearMemory() on memory pressure; avoid duplicate clears.
            Task {
                await FanqieAlignmentCache.shared.clearMemory()
                await self?.trim(level: 15)
            }
        }
        source.resume()
        memoryPressureSource = source
        #endif
    }

    // MARK: - Private storage & config

    /// Application Support (0700 private directory, zero Keychain prompts) + Caches/MyDouyinCore.
    /// On iOS/iPadOS, Go Core's `checkIOSDataDir` requires the sandbox's `Library/Application Support` root itself.
    static func directories() throws -> (data: String, cache: String) {
        let fm = FileManager.default
        let supportRoot = try fm.url(for: .applicationSupportDirectory, in: .userDomainMask, appropriateFor: nil, create: true)
        #if os(macOS)
        let appData = supportRoot.appending(path: "MyDouyinApple", directoryHint: .isDirectory)
        try fm.createDirectory(at: appData, withIntermediateDirectories: true)
        #else
        let appData = supportRoot
        #endif
        try? fm.setAttributes([.posixPermissions: 0o700], ofItemAtPath: appData.path)
        // Exclude anonymous Fanqie device profile from iCloud/device-transfer backups
        // so two phones do not clone the same device_id/install_id.
        var fanqieDeviceURL = appData.appending(path: "fanqie/fanqie-app-device.json")
        if fm.fileExists(atPath: fanqieDeviceURL.path) {
            var values = URLResourceValues()
            values.isExcludedFromBackup = true
            try? fanqieDeviceURL.setResourceValues(values)
        }

        let caches = try fm.url(for: .cachesDirectory, in: .userDomainMask, appropriateFor: nil, create: true)
            .appending(path: "MyDouyinCore", directoryHint: .isDirectory)
        try fm.createDirectory(at: caches, withIntermediateDirectories: true)
        return (appData.path, caches.path)
    }

    private static let deviceIDKey = "MyDouyinApple.deviceId"

    private static func startConfig() async -> CoreStartConfig {
        let defaults = UserDefaults.standard
        let deviceID: String
        if let saved = defaults.string(forKey: deviceIDKey), !saved.isEmpty {
            deviceID = saved
        } else {
            deviceID = UUID().uuidString.lowercased()
            defaults.set(deviceID, forKey: deviceIDKey)
        }
        #if os(macOS)
        let deviceName = (SCDynamicStoreCopyComputerName(nil, nil) as String?) ?? ProcessInfo.processInfo.hostName
        let platformSuffix = "-macos"
        #elseif canImport(UIKit)
        let deviceName = await MainActor.run { UIDevice.current.name }
        let isPad = await MainActor.run { UIDevice.current.userInterfaceIdiom == .pad }
        let platformSuffix = isPad ? "-ipados" : "-ios"
        #else
        let deviceName = "Apple"
        let platformSuffix = "-apple"
        #endif
        let version = (Bundle.main.object(forInfoDictionaryKey: "CFBundleShortVersionString") as? String ?? "1.0.0") + platformSuffix
        return CoreStartConfig(
            deviceId: deviceID,
            deviceName: deviceName,
            appVersion: version,
            systemProxy: currentSystemProxyURL(),
            enabledModes: AppleMode.allCoreModeIDs
        )
    }

    nonisolated static func currentSystemProxyURL() -> String {
        guard let settings = CFNetworkCopySystemProxySettings()?.takeRetainedValue() as? [String: Any] else {
            return ""
        }
        return proxyURL(fromSystemSettings: settings)
    }

    nonisolated static func proxyURL(fromSystemSettings settings: [String: Any]) -> String {
        let httpEnabled = (settings[kCFNetworkProxiesHTTPEnable as String] as? NSNumber)?.boolValue ?? false
        if httpEnabled,
           let host = settings[kCFNetworkProxiesHTTPProxy as String] as? String, !host.isEmpty,
           let port = (settings[kCFNetworkProxiesHTTPPort as String] as? NSNumber)?.intValue, port > 0 {
            return "http://\(host):\(port)"
        }
        #if os(macOS)
        let socksEnabled = (settings[kCFNetworkProxiesSOCKSEnable as String] as? NSNumber)?.boolValue ?? false
        if socksEnabled,
           let host = settings[kCFNetworkProxiesSOCKSProxy as String] as? String, !host.isEmpty,
           let port = (settings[kCFNetworkProxiesSOCKSPort as String] as? NSNumber)?.intValue, port > 0 {
            return "socks5://\(host):\(port)"
        }
        #endif
        return ""
    }
}
