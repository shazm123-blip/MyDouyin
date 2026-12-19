import Foundation
import Testing
@testable import MyDouyinKit

struct NetworkPrivacyTests {
    @Test func coreCredentialsStayOnLoopback() throws {
        for address in ["http://outside.invalid", "http://user@127.0.0.1", "http://127.0.0.1.evil.invalid", "file://localhost/api"] {
            #expect(throws: CoreClientError.self) {
                _ = try CoreClient(endpoint: CoreEndpoint(apiBaseUrl: address, token: "dummy"))
            }
        }
        let client = try CoreClient(endpoint: CoreEndpoint(apiBaseUrl: "http://127.0.0.1:9080", token: "dummy"))
        #expect(client.tokenizedURL("/video")?.query == "token=dummy")
        #expect(client.tokenizedURL("http://192.168.1.9/video")?.absoluteString == "http://192.168.1.9/video")
        #expect(client.tokenizedURL("http://user@127.0.0.1:9080/video")?.query == nil)
        #expect(client.session.delegate is URLSessionTaskDelegate)
    }

    @Test func speechAndMediaHaveSeparatePolicies() throws {
        for address in ["https://service.invalid/v1", "http://127.0.0.1:8800", "http://192.168.2.3", "http://[fd01::3]"] {
            let url = try #require(URL(string: address))
            #expect(NetworkPrivacy.permitsSpeech(url))
        }
        for address in ["http://service.invalid", "http://192.168.1.1.example.org", "https://user@service.invalid", "file:///text"] {
            let url = try #require(URL(string: address))
            #expect(!NetworkPrivacy.permitsSpeech(url))
        }
        var request = URLRequest(url: try #require(URL(string: "http://media.invalid/subtitle")))
        #expect(PrivateRequestDelegate.mayRedirect(request))
        request.httpMethod = "POST"
        #expect(!PrivateRequestDelegate.mayRedirect(request))
        request.httpMethod = "GET"
        request.setValue("Bearer dummy", forHTTPHeaderField: "Authorization")
        #expect(!PrivateRequestDelegate.mayRedirect(request))
        let local = URLRequest(url: try #require(URL(string: "http://localhost/image?token=dummy")))
        #expect(!PrivateRequestDelegate.mayRedirect(local))
    }
}
