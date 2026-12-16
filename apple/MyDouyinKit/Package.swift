// swift-tools-version: 6.0
import PackageDescription

let package = Package(
    name: "MyDouyinKit",
    platforms: [
        .macOS(.v15),
        .iOS(.v18),
    ],
    products: [
        .library(
            name: "MyDouyinKit",
            targets: ["MyDouyinKit"]
        ),
        .library(
            name: "MyDouyinActivityShared",
            targets: ["MyDouyinActivityShared"]
        ),
    ],
    targets: [
        .binaryTarget(
            name: "MyDouyinCore",
            path: "../MyDouyinCore.xcframework"
        ),
        /// Ultra-lightweight pure-Swift target (zero Go Core linkage) shared with
        /// MyDouyinLiveActivity.appex so the Widget Extension stays tiny (~100 KB)
        /// and well under iOS's 30 MB WidgetKit jetsam limit.
        .target(
            name: "MyDouyinActivityShared",
            swiftSettings: [
                .swiftLanguageMode(.v6),
            ]
        ),
        .target(
            name: "MyDouyinKit",
            dependencies: ["MyDouyinCore", "MyDouyinActivityShared"],
            swiftSettings: [
                .swiftLanguageMode(.v6),
            ]
        ),
        .testTarget(
            name: "MyDouyinKitTests",
            dependencies: ["MyDouyinKit"],
            swiftSettings: [
                .swiftLanguageMode(.v6),
            ]
        ),
    ]
)
