import MyDouyinActivityShared
import Testing
@testable import MyDouyinKit

struct AuditP3Tests {
    @Test func activityColorMathParsesSRGBComponents() {
        let black = ActivityColorMath.sRGBComponents(hex: 0x000000)
        #expect(black.red == 0.0 && black.green == 0.0 && black.blue == 0.0)

        let white = ActivityColorMath.sRGBComponents(hex: 0xFFFFFF)
        #expect(white.red == 1.0 && white.green == 1.0 && white.blue == 1.0)

        let biliPink = ActivityColorMath.sRGBComponents(hex: 0xFFFB7299)
        #expect(abs(biliPink.red - (251.0 / 255.0)) < 0.0001)
        #expect(abs(biliPink.green - (114.0 / 255.0)) < 0.0001)
        #expect(abs(biliPink.blue - (153.0 / 255.0)) < 0.0001)
    }

    @Test func episodeGroupSliceCoversTotalCleanly() {
        let r0 = VideoPlaybackEngine.episodeGroupSlice(totalCount: 65, groupIndex: 0, groupSize: 30)
        #expect(r0 == 0..<30)
        let r2 = VideoPlaybackEngine.episodeGroupSlice(totalCount: 65, groupIndex: 2, groupSize: 30)
        #expect(r2 == 60..<65)
        let clamped = VideoPlaybackEngine.episodeGroupSlice(totalCount: 10, groupIndex: 5, groupSize: 30)
        #expect(clamped == 0..<10)
    }
}
