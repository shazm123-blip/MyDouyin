import Foundation

/// The picker tags stay numeric. Format only the text displayed or spoken.
public enum PlaybackSpeed {
    public static let video = [0.5, 0.75, 1.0, 1.25, 1.5, 2.0, 3.0]
    public static let audio = [0.75, 1.0, 1.25, 1.5, 1.75, 2.0, 2.5, 3.0]
    public static let defaults = [0.75, 1.0, 1.25, 1.5, 2.0]

    public static func label(_ rate: Double, spoken: Bool = false, locale: Locale = .autoupdatingCurrent) -> String {
        rate.formatted(.number.locale(locale).precision(.fractionLength(0...2))) + (spoken ? " 倍" : "×")
    }
}
