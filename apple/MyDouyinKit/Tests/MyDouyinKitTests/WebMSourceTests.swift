import JavaScriptCore
import Testing
@testable import MyDouyinKit

struct WebMSourceTests {
    @Test func clusterOffsetsAreRelativeToSegmentAndTimeUsesScale() throws {
        let context = try #require(JSContext())
        context.evaluateScript(WebMSource.script)
        #expect(context.exception == nil)
        // Empty EBML header, unknown-size segment, 2 ms ticks, two cue points.
        context.evaluateScript("""
            const head = new Uint8Array([
                0x1a,0x45,0xdf,0xa3,0x80, 0x18,0x53,0x80,0x67,0xff,
                0x15,0x49,0xa9,0x66,0x87, 0x2a,0xd7,0xb1,0x83,0x1e,0x84,0x80,
                0x1c,0x53,0xbb,0x6b,0x95,
                0xbb,0x88, 0xb3,0x81,0, 0xb7,0x83,0xf1,0x81,38,
                0xbb,0x89, 0xb3,0x82,0x03,0xe8, 0xb7,0x83,0xf1,0x81,100
            ]);
            const parsed = webmIndex(head, 200);
            """)
        #expect(context.exception == nil)
        #expect(context.evaluateScript("parsed.init.length")?.toInt32() == 22)
        #expect(context.evaluateScript("parsed.cues[0].offset")?.toInt32() == 48)
        #expect(context.evaluateScript("parsed.cues[1].offset")?.toInt32() == 110)
        #expect(context.evaluateScript("parsed.cues[1].time")?.toDouble() == 2)
        for invalid in ["head.slice(0, 42), 200", "head, 110", "new Uint8Array(8), 200"] {
            context.evaluateScript("webmIndex(\(invalid))")
            #expect(context.exception != nil)
            context.exception = nil
        }
    }

    @Test func attachWebMHandleExposesPauseAndDetach() throws {
        let context = try #require(JSContext())
        context.evaluateScript("var window = {};")
        context.evaluateScript(WebMSource.script)
        #expect(context.exception == nil)

        context.evaluateScript("""
            const state = { paused: 0, removedSrc: 0, loaded: 0, src: '' };
            const video = {
                set src(v) { state.src = v; },
                get src() { return state.src; },
                play() { return Promise.resolve(); },
                pause() { state.paused++; },
                removeAttribute(name) { if (name === 'src') { state.removedSrc++; state.src = ''; } },
                load() { state.loaded++; }
            };
            const feed = attachWebM(video, 'http://127.0.0.1:9999/v.webm');
            feed.pause();
            feed.detach();
            """)
        #expect(context.exception == nil)
        #expect(context.evaluateScript("state.paused")?.toInt32() == 2)
        #expect(context.evaluateScript("state.removedSrc")?.toInt32() == 1)
        #expect(context.evaluateScript("state.loaded")?.toInt32() == 1)
    }
}
