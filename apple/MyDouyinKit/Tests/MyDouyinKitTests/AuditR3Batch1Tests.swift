import Foundation
import MyDouyinActivityShared
import Testing

struct AuditR3Batch1Tests {
    private static func relativeLuminance(hex: UInt32) -> Double {
        let c = ActivityColorMath.sRGBComponents(hex: hex)
        func lin(_ v: Double) -> Double {
            v <= 0.03928 ? v / 12.92 : pow((v + 0.055) / 1.055, 2.4)
        }
        return 0.2126 * lin(c.red) + 0.7152 * lin(c.green) + 0.0722 * lin(c.blue)
    }

    private static func contrastRatio(_ a: UInt32, _ b: UInt32) -> Double {
        let la = relativeLuminance(hex: a)
        let lb = relativeLuminance(hex: b)
        let hi = max(la, lb)
        let lo = min(la, lb)
        return (hi + 0.05) / (lo + 0.05)
    }

    @Test func liveActivityLightModeAccentsMeetWCAGAA() {
        let darkAccents: [UInt32] = [0xFF755C, 0x2E9BFF, 0x30D158, 0xFF9F0A, 0xFF7EA3, 0xFF6B63, 0xFF7959]
        for dark in darkAccents {
            #expect(ActivityColorMath.accessibleHex(darkHex: dark, isDark: true) == dark)
            let light = ActivityColorMath.accessibleHex(darkHex: dark, isDark: false)
            let ratio = Self.contrastRatio(light, 0xFFFFFF)
            #expect(ratio >= 4.5, "Light accent 0x\(String(light, radix: 16)) contrast \(ratio) < 4.5")
        }
    }
}
