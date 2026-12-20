import Foundation
import Testing
@testable import MyDouyinKit

struct AuditR3Batch2Tests {
    @Test @MainActor func visibilityBoxMutatesInPlaceWithoutValueCopy() {
        let box = VisibilityBox()
        let ref = box
        box.ids.insert("yt:video-1")
        box.ids.insert("yt:video-2")
        #expect(ref === box)
        #expect(ref.ids == Set(["yt:video-1", "yt:video-2"]))
        box.ids.remove("yt:video-1")
        #expect(ref.ids == Set(["yt:video-2"]))
    }
}
