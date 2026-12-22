import MyDouyinKit
import SwiftUI
import WebKit
#if canImport(AppKit)
import IOKit.pwr_mgt
#elseif canImport(UIKit)
import UIKit
#endif

#if os(iOS)
private typealias PlatformWebViewRepresentable = UIViewRepresentable
#else
private typealias PlatformWebViewRepresentable = NSViewRepresentable
#endif

/// Shared `WKWebView` creation and teardown helper for embedded video surfaces.
@MainActor
enum WebVideoSurfaceFactory {
    /// Share one non-persistent data store across video surfaces so switching videos
    /// or opening windows does not spawn a separate WebContent process every time.
    private static let sharedNonPersistentStore = WKWebsiteDataStore.nonPersistent()

    static func makeWebView(
        messageHandler: (any WKScriptMessageHandler, name: String)? = nil,
        transparentNonScrolling: Bool = false
    ) -> WKWebView {
        let config = WKWebViewConfiguration()
        config.websiteDataStore = sharedNonPersistentStore
        config.mediaTypesRequiringUserActionForPlayback = []
        #if os(iOS)
        config.allowsInlineMediaPlayback = true
        #endif
        if let (handler, name) = messageHandler {
            config.userContentController.add(handler, name: name)
        }
        let view = WKWebView(frame: .zero, configuration: config)
        #if os(iOS)
        if transparentNonScrolling {
            view.isOpaque = false
            view.scrollView.isScrollEnabled = false
        }
        #endif
        return view
    }

    static func teardown(_ view: WKWebView, messageHandlerName: String? = nil) {
        view.navigationDelegate = nil
        if let messageHandlerName {
            view.configuration.userContentController.removeScriptMessageHandler(forName: messageHandlerName)
        }
        view.evaluateJavaScript(
            "try{window.detachWebVideo?.();document.querySelectorAll('video').forEach(v=>{v.pause();v.removeAttribute('src');v.load();});}catch{}",
            completionHandler: nil
        )
        view.stopLoading()
        view.loadHTMLString("", baseURL: nil)
    }
}

@MainActor
private protocol WebVideoSurfaceCoordinator: AnyObject {
    associatedtype Configuration
    func makeWebView(for configuration: Configuration) -> WKWebView
    func updateWebView(_ webView: WKWebView, for configuration: Configuration)
    func dismantleWebView(_ webView: WKWebView)
}

/// Unifies `#if os(iOS)` `UIViewRepresentable` and `#if os(macOS)` `NSViewRepresentable`
/// scaffolding for `WKWebView`-backed video surfaces.
private struct ManagedWKWebView<Coordinator: WebVideoSurfaceCoordinator>: PlatformWebViewRepresentable {
    let configuration: Coordinator.Configuration
    let makeCoordinatorBlock: () -> Coordinator

    func makeCoordinator() -> Coordinator { makeCoordinatorBlock() }

    #if os(iOS)
    func makeUIView(context: Context) -> WKWebView {
        context.coordinator.makeWebView(for: configuration)
    }

    func updateUIView(_ view: WKWebView, context: Context) {
        context.coordinator.updateWebView(view, for: configuration)
    }

    static func dismantleUIView(_ view: WKWebView, coordinator: Coordinator) {
        coordinator.dismantleWebView(view)
    }
    #else
    func makeNSView(context: Context) -> WKWebView {
        context.coordinator.makeWebView(for: configuration)
    }

    func updateNSView(_ view: WKWebView, context: Context) {
        context.coordinator.updateWebView(view, for: configuration)
    }

    static func dismantleNSView(_ view: WKWebView, coordinator: Coordinator) {
        coordinator.dismantleWebView(view)
    }
    #endif
}

// Only local media is loaded. AVPlayer supplies the audio clock, transport,
// rate and seeking. Hold audio until the corresponding VP9 frame is ready.
struct WebMVideoSurface: View {
    let engine: VideoPlaybackEngine
    let videoURL: URL
    let sessionID: String
    let fill: Bool
    let pausedPosition: Double?
    var isBackgrounded: Bool = false

    @MainActor
    private final class Coordinator: WebVideoSurfaceCoordinator {
        var clock: Task<Void, Never>?
        private var fill = false
        private var pausedPosition: Double?
        private var inBackground = false
        private var pausedForBackground = false
        private let changes = AsyncStream<Void>.makeStream(bufferingPolicy: .bufferingNewest(1))
        #if os(macOS)
        private var sleepAssertionID: IOPMAssertionID = 0
        #else
        private var preventingSleep = false
        #endif

        private func updateSleepPrevention(active: Bool) {
            #if os(macOS)
            if active {
                guard sleepAssertionID == 0 else { return }
                var id: IOPMAssertionID = 0
                let res = IOPMAssertionCreateWithName(
                    kIOPMAssertionTypePreventUserIdleDisplaySleep as CFString,
                    IOPMAssertionLevel(kIOPMAssertionLevelOn),
                    "MyDouyin WebM Video Playback" as CFString,
                    &id
                )
                if res == kIOReturnSuccess {
                    sleepAssertionID = id
                }
            } else if sleepAssertionID != 0 {
                IOPMAssertionRelease(sleepAssertionID)
                sleepAssertionID = 0
            }
            #else
            guard preventingSleep != active else { return }
            preventingSleep = active
            UIApplication.shared.isIdleTimerDisabled = active
            #endif
        }

        func updateWebView(_ webView: WKWebView, for parent: WebMVideoSurface) {
            guard fill != parent.fill || pausedPosition != parent.pausedPosition || inBackground != parent.isBackgrounded else { return }
            fill = parent.fill
            pausedPosition = parent.pausedPosition
            inBackground = parent.isBackgrounded
            if inBackground {
                updateSleepPrevention(active: false)
                if !pausedForBackground {
                    pausedForBackground = true
                    webView.evaluateJavaScript("window.pauseWebVideo?.()", completionHandler: nil)
                }
            } else {
                pausedForBackground = false
            }
            changes.continuation.yield(())
        }

        func makeWebView(for parent: WebMVideoSurface) -> WKWebView {
            let view = WebVideoSurfaceFactory.makeWebView(transparentNonScrolling: true)
            updateWebView(view, for: parent)
            let url = parent.videoURL
            let engine = parent.engine
            let id = parent.sessionID
            guard url.host == "127.0.0.1" || url.host == "localhost" || url.host == "::1",
                  let encoded = try? JSONEncoder().encode(url.absoluteString) else {
                engine.webVideoState(sessionID: id, ready: false, failed: true)
                return view
            }
            #if os(iOS)
            let loader = WebMSource.script
            #else
            let loader = """
                function attachWebM(video,url) {
                  video.src=url;
                  video.play().catch(e=>{if(e.name!='AbortError')failed=true});
                  const fn = t=>t;
                  fn.pause = ()=>{try{video.pause();}catch{}};
                  fn.detach = ()=>{try{video.pause();video.removeAttribute('src');video.load();}catch{}};
                  return fn;
                }
                """
            #endif
            view.loadHTMLString("""
                <meta name="viewport" content="width=device-width,initial-scale=1">
                <style>body{margin:0;background:black}video{width:100%;height:100%;object-fit:contain}</style>
                <video muted playsinline preload="auto"></video>
                <script>
                const v=document.querySelector('video');
                v.muted=true;
                \(loader)
                const feed=attachWebM(v, \(String(decoding: encoded, as: UTF8.self)));
                let failed=false;
                window.pauseWebVideo=()=>{
                  try{feed.pause?.();}catch{}
                  try{v.pause();}catch{}
                };
                window.detachWebVideo=()=>{
                  try{feed.detach?.();}catch{}
                  try{v.pause();v.removeAttribute('src');v.load();}catch{}
                };
                window.syncFrame=(t,rate,fill,paused)=>{
                  t=feed(t);
                  if(v.error || failed) return -1;
                  v.style.objectFit=fill?'cover':'contain';
                  if(paused) v.pause();
                  if(t===null || v.readyState<1 || v.seeking) return 0;
                  let delta=t-v.currentTime;
                  if(Math.abs(delta)>0.45){v.currentTime=t;return 0;}
                  if(paused) return 1;
                  if(v.readyState<2){if(v.paused && !v.ended) v.play().catch(()=>{});return 0;}
                  if(rate<=0){v.pause();return 1;}
                  v.playbackRate=Math.max(.25,rate+Math.max(-.08,Math.min(.08,delta*.6)));
                  if(v.paused && !v.ended) v.play().catch(e=>{if(e.name!='AbortError')failed=true});
                  return 1;
                };
                </script>
                """, baseURL: url.deletingLastPathComponent())
            let events = changes.stream
            clock = Task { @MainActor [weak view, weak self] in
                defer { self?.updateSleepPrevention(active: false) }
                var changes = events.makeAsyncIterator()
                var waiting = 0
                while !Task.isCancelled, let view, let self, engine.session?.sessionId == id {
                    if self.inBackground {
                        self.updateSleepPrevention(active: false)
                        if !self.pausedForBackground {
                            self.pausedForBackground = true
                            _ = try? await view.evaluateJavaScript("window.pauseWebVideo?.()")
                        }
                        guard await changes.next() != nil else { break }
                        waiting = 0
                        continue
                    }
                    let paused = !engine.isPlaying
                    self.updateSleepPrevention(active: !paused)
                    let t = paused ? engine.currentTimeSec : engine.player.currentTime().seconds
                    let rate = engine.player.timeControlStatus == .playing ? engine.player.rate : 0
                    let result = try? await view.evaluateJavaScript(
                        "window.syncFrame?.(\(t.isFinite ? t : 0),\(rate),\(self.fill),\(paused))") as? Int
                    guard !Task.isCancelled else { break }
                    waiting = result == 1 ? 0 : waiting + 1
                    let failed = result == -1 || (!paused && waiting > 160)
                    engine.webVideoState(sessionID: id, ready: result == 1, failed: failed)
                    if failed { break }
                    // A stable paused frame needs no timer. Buffer a wake-up if
                    // playback, seek or crop changed while JavaScript was running.
                    if paused && (result == 1 || waiting >= 16) {
                        guard await changes.next() != nil else { break }
                        waiting = 0
                    } else {
                        try? await Task.sleep(for: .milliseconds(350))
                    }
                }
            }
            return view
        }

        func dismantleWebView(_ webView: WKWebView) {
            clock?.cancel()
            clock = nil
            updateSleepPrevention(active: false)
            changes.continuation.finish()
            WebVideoSurfaceFactory.teardown(webView)
        }
    }

    var body: some View {
        ManagedWKWebView(configuration: self) { Coordinator() }
    }
}

struct YouTubePlayerSurface: View {
    private static let origin = URL(string: "https://\(Bundle.main.bundleIdentifier ?? "dev.margbug.mydouyin.mac")/")
    let engine: VideoPlaybackEngine
    let session: CorePlaySession
    var isBackgrounded: Bool = false

    @MainActor
    private final class Coordinator: NSObject, WKScriptMessageHandler, WKNavigationDelegate, WebVideoSurfaceCoordinator {
        weak var engine: VideoPlaybackEngine?
        private weak var webView: WKWebView?
        var clock: Task<Void, Never>?
        private var isBackgrounded: Bool
        private var isPlayingState = false
        let sessionID: String

        init(_ parent: YouTubePlayerSurface) {
            engine = parent.engine
            isBackgrounded = parent.isBackgrounded
            sessionID = parent.session.sessionId
        }

        private func startClockIfNeeded() {
            guard !isBackgrounded, isPlayingState, clock == nil, let view = webView else { return }
            clock = Task { @MainActor [weak view, weak self] in
                while !Task.isCancelled {
                    do { try await Task.sleep(for: .seconds(1)) } catch { return }
                    guard let view, let self, !self.isBackgrounded,
                          self.engine?.session?.sessionId == self.sessionID,
                          self.engine?.usingYouTubePlayer == true else { return }
                    _ = try? await view.evaluateJavaScript("report()")
                }
            }
        }

        func makeWebView(for parent: YouTubePlayerSurface) -> WKWebView {
            let view = WebVideoSurfaceFactory.makeWebView(messageHandler: (self, name: "progress"))
            view.navigationDelegate = self
            webView = view
            isBackgrounded = parent.isBackgrounded
            parent.engine.youtubeCommand = { [weak view] command in
                view?.evaluateJavaScript("window.player?.\(command)")
            }
            view.loadHTMLString(
                YouTubePlayerSurface.page(
                    id: parent.session.id,
                    start: Int(parent.engine.currentTimeSec),
                    rate: parent.engine.playbackRate
                ),
                baseURL: YouTubePlayerSurface.origin
            )
            return view
        }

        func updateWebView(_ webView: WKWebView, for configuration: YouTubePlayerSurface) {
            self.webView = webView
            guard isBackgrounded != configuration.isBackgrounded else { return }
            isBackgrounded = configuration.isBackgrounded
            if isBackgrounded {
                clock?.cancel()
                clock = nil
            } else {
                startClockIfNeeded()
            }
        }

        func dismantleWebView(_ webView: WKWebView) {
            clock?.cancel()
            clock = nil
            self.webView = nil
            if engine?.session == nil || engine?.session?.sessionId == sessionID {
                engine?.youtubeCommand = nil
            }
            WebVideoSurfaceFactory.teardown(webView, messageHandlerName: "progress")
        }

        func userContentController(_ controller: WKUserContentController, didReceive message: WKScriptMessage) {
            guard message.frameInfo.isMainFrame, let values = message.body as? [NSNumber],
                  values.count == 3 else { return }
            webView = message.webView
            isPlayingState = values[0].intValue == 1
            // WebKit throttles JavaScript timers in occluded windows. Read the
            // official clock from the host only while actively playing in the foreground.
            if !isPlayingState || isBackgrounded {
                clock?.cancel()
                clock = nil
            } else {
                startClockIfNeeded()
            }
            engine?.youtubePlayerUpdate(sessionID: sessionID, state: values[0].intValue,
                                        seconds: values[1].doubleValue, duration: values[2].doubleValue)
        }

        func webView(_ webView: WKWebView, decidePolicyFor action: WKNavigationAction,
                     decisionHandler: @escaping @MainActor (WKNavigationActionPolicy) -> Void) {
            if action.targetFrame?.isMainFrame == false || action.request.url?.scheme == "about" {
                decisionHandler(.allow)
            } else if action.navigationType == .other && action.request.url == YouTubePlayerSurface.origin {
                decisionHandler(.allow)
            } else {
                decisionHandler(.cancel)
            }
        }
    }

    var body: some View {
        ManagedWKWebView(configuration: self) { Coordinator(self) }
    }

    static func page(id: String, start: Int, rate: Double) -> String {
        guard id.wholeMatch(of: /[A-Za-z0-9_-]{11}/) != nil else { return "" }
        return """
        <!doctype html><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
        <style>html,body,#player{width:100%;height:100%;margin:0;border:0;background:black;color:white}</style>
        <div id="player">正在加载 YouTube…</div>
        <script>
        var player, timeout;
        function watchBuffer() {
          clearTimeout(timeout);
          timeout=setTimeout(failed,30000);
        }
        function report() {
          if (!player) return;
          const state=player.getPlayerState();
          if (state===3 && !timeout) watchBuffer();
          if ([0,1,2,5].includes(state)) { clearTimeout(timeout); timeout=null; }
          window.webkit.messageHandlers.progress.postMessage(
            [player.getPlayerState(),player.getCurrentTime(),player.getDuration()]);
        }
        function failed() {
          clearTimeout(timeout);
          if (player?.destroy) player.destroy();
          player=null;
          document.body.textContent='无法嵌入此视频，请在 YouTube 打开或切回原生画质。';
        }
        watchBuffer();
        function onYouTubeIframeAPIReady() {
          if (!document.getElementById('player')) return;
          player=new YT.Player('player',{videoId:'\(id)',width:'100%',height:'100%',
            playerVars:{start:\(start),playsinline:1,origin:location.origin},
            events:{
              onReady:()=>{watchBuffer();player.setPlaybackRate(\(rate));player.playVideo()},
              onAutoplayBlocked:()=>{clearTimeout(timeout);timeout=null},
              onStateChange:report,
              onError:failed
            }});
        }
        </script>
        <script src="https://www.youtube.com/iframe_api" onerror="failed()"></script>
        """
    }
}
