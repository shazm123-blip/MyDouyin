import Foundation
import Network

enum NetworkPrivacy {
    static func isCoreAddress(_ url: URL) -> Bool {
        guard let scheme = url.scheme?.lowercased(), ["http", "https"].contains(scheme),
              url.user == nil, url.password == nil, let host = url.host?.lowercased() else { return false }
        return ["127.0.0.1", "localhost", "[::1]", "::1"].contains(host)
    }

    static func permitsSpeech(_ url: URL) -> Bool {
        guard let host = url.host, !host.isEmpty, url.user == nil, url.password == nil else { return false }
        if url.scheme?.lowercased() == "https" || isCoreAddress(url) { return true }
        guard url.scheme?.lowercased() == "http" else { return false }
        // Allow an explicitly configured LAN speech server, never infer locality from DNS.
        if let ip = IPv4Address(host) {
            let b = ip.rawValue
            return b[0] == 10 || (b[0] == 172 && (16...31).contains(b[1])) ||
                (b[0] == 192 && b[1] == 168) || ip.isLinkLocal
        }
        if let ip = IPv6Address(host.trimmingCharacters(in: CharacterSet(charactersIn: "[]"))) {
            return ip.rawValue[0] & 0xfe == 0xfc || ip.isLinkLocal
        }
        return false
    }
}

/// Never replay a Core token, speech key or reading text. Only ordinary
/// external media GETs can follow redirects.
final class PrivateRequestDelegate: NSObject, URLSessionTaskDelegate {
    static let shared = PrivateRequestDelegate()
    static let speechSession = URLSession(configuration: .ephemeral, delegate: shared, delegateQueue: nil)

    static func mayRedirect(_ request: URLRequest) -> Bool {
        guard let url = request.url, request.httpMethod == "GET",
              request.value(forHTTPHeaderField: "Authorization") == nil,
              !NetworkPrivacy.isCoreAddress(url) else { return false }
        return url.scheme == "http" || url.scheme == "https"
    }

    func urlSession(_ session: URLSession, task: URLSessionTask, willPerformHTTPRedirection response: HTTPURLResponse,
                    newRequest request: URLRequest, completionHandler: @escaping @Sendable (URLRequest?) -> Void) {
        completionHandler(task.originalRequest.map(Self.mayRedirect) == true ? request : nil)
    }
}
