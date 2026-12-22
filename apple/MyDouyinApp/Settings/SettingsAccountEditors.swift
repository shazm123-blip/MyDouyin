import CoreImage.CIFilterBuiltins
import ImageIO
import MyDouyinKit
import SwiftUI
#if os(macOS)
import AppKit
#elseif canImport(UIKit)
import UIKit
#endif

// MARK: - WebDAV & Proxy Config Editors

struct WebDAVConfigEditor: View {
    @Environment(AppStore.self) private var store
    @Environment(\.dynamicTypeSize) private var dynamicTypeSize
    @State private var url = ""
    @State private var dir = "/MyDouyin"
    @State private var user = ""
    @State private var password = ""
    @State private var passphrase = ""
    @State private var isTesting = false
    @State private var isSyncing = false

    var body: some View {
        Group {
            TextField("WebDAV 地址（如 坚果云 / NAS）", text: $url)
                .autocorrectionDisabled()
                .textContentType(.URL)
                #if os(iOS)
                .keyboardType(.URL)
                .textInputAutocapitalization(.never)
                #endif
            TextField("目录路径", text: $dir)
                .autocorrectionDisabled()
                #if os(iOS)
                .textInputAutocapitalization(.never)
                #endif
            TextField("账号", text: $user)
                .autocorrectionDisabled()
                .textContentType(.username)
                #if os(iOS)
                .textInputAutocapitalization(.never)
                #endif
            SecureField(store.webdavView.passwordSet ? "密码（已保存，留空不变）" : "密码", text: $password)
                .textContentType(.password)
            SecureField(store.webdavView.passphraseSet ? "加密口令（已保存，至少 8 位）" : "加密口令（至少 8 位）", text: $passphrase)
                .textContentType(.password)

            let buttonLayout = dynamicTypeSize.isAccessibilitySize
                ? AnyLayout(VStackLayout(alignment: .leading, spacing: 10))
                : AnyLayout(HStackLayout(spacing: 10))
            buttonLayout {
                Button {
                    Task { await saveAndTest() }
                } label: {
                    if isTesting {
                        HStack(spacing: 6) {
                            ProgressView().controlSize(.small)
                            Text("测试中…")
                        }
                    } else {
                        Text("保存并测试")
                    }
                }
                .buttonStyle(.borderedProminent)
                .disabled(isTesting || isSyncing)

                Button("立即上传") {
                    Task {
                        guard !isSyncing else { return }
                        isSyncing = true
                        defer { isSyncing = false }
                        await store.syncWebDAVNow(upload: true)
                    }
                }
                .buttonStyle(.bordered)
                .disabled(isTesting || isSyncing)

                Button("云端拉取") {
                    Task {
                        guard !isSyncing else { return }
                        isSyncing = true
                        defer { isSyncing = false }
                        await store.syncWebDAVNow(upload: false)
                    }
                }
                .buttonStyle(.bordered)
                .disabled(isTesting || isSyncing)
            }

            if !store.lastSyncNotice.isEmpty {
                Text(store.lastSyncNotice)
                    .font(.caption)
                    .foregroundStyle(.secondary)
            }
        }
        .onAppear {
            url = store.webdavView.url
            dir = store.webdavView.dir.isEmpty ? "/MyDouyin" : store.webdavView.dir
            user = store.webdavView.user
        }
    }

    private func saveAndTest() async {
        guard !isTesting, let client = store.client else { return }
        isTesting = true
        defer { isTesting = false }
        do {
            _ = try await client.updateWebDAV(CoreWebDAVPatch(
                url: url.trimmingCharacters(in: .whitespacesAndNewlines),
                dir: dir.trimmingCharacters(in: .whitespacesAndNewlines),
                user: user.trimmingCharacters(in: .whitespacesAndNewlines),
                password: password.isEmpty ? nil : password,
                passphrase: passphrase.isEmpty ? nil : passphrase
            ))
            _ = try await client.testWebDAV()
            await store.refreshAuthAndSettings()
            store.showToast("WebDAV 连接测试通过")
        } catch {
            store.showToast(error.localizedDescription)
        }
    }
}

struct ProxyConfigEditor: View {
    @Environment(AppStore.self) private var store
    @State private var proxyText = ""
    @State private var isApplying = false

    var body: some View {
        Group {
            TextField("留空跟随系统代理（例如 http://127.0.0.1:7890）", text: $proxyText)
                .autocorrectionDisabled()
                #if os(iOS)
                .keyboardType(.URL)
                .textInputAutocapitalization(.never)
                #endif
            Button {
                Task {
                    guard !isApplying, let client = store.client else { return }
                    isApplying = true
                    defer { isApplying = false }
                    let trimmed = proxyText.trimmingCharacters(in: .whitespacesAndNewlines)
                    do {
                        let updated = try await client.updateSettings(["proxyUrl": .string(trimmed)])
                        await store.refreshAuthAndSettings()
                        store.showToast(updated.proxyUrl.isEmpty ? "已恢复跟随系统代理" : "已应用独立代理")
                    } catch {
                        store.showToast(error.localizedDescription)
                    }
                }
            } label: {
                if isApplying {
                    HStack(spacing: 6) {
                        ProgressView().controlSize(.small)
                        Text("正在应用…")
                    }
                } else {
                    Text("应用代理（仅对 YouTube 生效）")
                }
            }
            .buttonStyle(.bordered)
            .disabled(isApplying)
        }
        .onAppear {
            proxyText = store.coreSettings.proxyUrl
        }
    }
}

// MARK: - Pure-Go Account Auth Sheets & Detail

struct PureGoQRLoginSheet: View {
    @Environment(AppStore.self) private var store
    @Environment(\.dismiss) private var dismiss
    @Environment(\.scenePhase) private var scenePhase

    let mode: AppleMode
    var embeddedInNavigationStack: Bool = false

    @State private var qrStart: CoreQRStart?
    @State private var statusText = "正在获取登录二维码…"
    @State private var qrCGImage: CGImage?
    @State private var reloadNonce = 0
    @State private var canRetry = false
    @State private var isForeground = true
    @State private var qrStartedAt: ContinuousClock.Instant?
    @State private var qrPollIntervalSec: Int = 2

    private static let maxQRValiditySeconds: Duration = .seconds(300)

    var body: some View {
        Group {
            if embeddedInNavigationStack {
                qrBody
            } else {
                NavigationStack {
                    qrBody
                        .toolbar {
                            ToolbarItem(placement: .cancellationAction) {
                                Button("关闭") { dismiss() }
                            }
                        }
                }
            }
        }
        #if os(macOS)
        .frame(minWidth: 360, minHeight: 400)
        #endif
        .onChange(of: scenePhase, initial: true) { _, phase in
            isForeground = (phase == .active)
        }
        .task(id: reloadNonce) {
            await startQRSession()
        }
        .task(id: "\(reloadNonce)-\(qrStart?.sessionId ?? "")-\(isForeground)") {
            await pollQRWhileActive()
        }
    }

    private var qrBody: some View {
        VStack(spacing: 18) {
            if let qrCGImage {
                Image(qrCGImage, scale: 1.0, label: Text("\(mode.displayName) 登录二维码"))
                    .interpolation(.none)
                    .resizable()
                    .scaledToFit()
                    .frame(width: 200, height: 200)
                    .padding(14)
                    .background(Color.white, in: RoundedRectangle(cornerRadius: 16, style: .continuous))
            } else if !canRetry {
                ProgressView()
                    .frame(width: 200, height: 200)
            }

            if let code = qrStart?.userCode, !code.isEmpty {
                VStack(spacing: 8) {
                    Text("设备验证码：\(code)")
                        .font(.title3.weight(.bold).monospaced())
                        .textSelection(.enabled)
                    HStack(spacing: 12) {
                        Button("复制验证码") {
                            Self.copyToClipboard(code)
                            store.showToast("已复制验证码 \(code)")
                        }
                        .buttonStyle(.bordered)
                        if let rawURL = qrStart?.verificationUrl, let url = URL(string: rawURL) {
                            Link("打开验证页", destination: url)
                                .buttonStyle(.borderedProminent)
                        }
                    }
                }
            }

            Text(statusText)
                .font(.subheadline)
                .foregroundStyle(.secondary)
                .multilineTextAlignment(.center)
                .padding(.horizontal, 24)

            if canRetry {
                Button("重新获取二维码") {
                    reloadNonce += 1
                }
                .buttonStyle(.borderedProminent)
            }
        }
        .padding(24)
        .navigationTitle("\(mode.displayName) · 扫码登录")
        #if os(iOS)
        .navigationBarTitleDisplayMode(.inline)
        #endif
    }

    private func startQRSession() async {
        guard let client = store.client else { return }
        canRetry = false
        qrCGImage = nil
        qrStart = nil
        qrStartedAt = nil
        statusText = "正在获取登录二维码…"
        do {
            let started = try await client.startQR(mode: mode)
            guard !Task.isCancelled else { return }
            qrStart = started
            qrStartedAt = ContinuousClock.now
            qrPollIntervalSec = max(2, started.pollIntervalSec)
            statusText = started.hint.isEmpty ? "请使用对应 App 扫描二维码完成登录" : started.hint
            let qrTarget = started.qrUrl.isEmpty ? started.verificationUrl : started.qrUrl
            let rendered = await Task.detached(priority: .userInitiated) {
                Self.renderQRImage(from: qrTarget)
            }.value
            guard !Task.isCancelled else { return }
            qrCGImage = rendered
        } catch {
            if !Task.isCancelled {
                statusText = error.localizedDescription
                canRetry = true
            }
        }
    }

    private func pollQRWhileActive() async {
        guard isForeground, !canRetry, let started = qrStart, let client = store.client else { return }
        do {
            var pollInterval = max(2, qrPollIntervalSec)
            while !Task.isCancelled && isForeground {
                if let startedAt = qrStartedAt, startedAt.duration(to: .now) >= Self.maxQRValiditySeconds {
                    statusText = "二维码已过期，请重新获取"
                    canRetry = true
                    return
                }
                try await Task.sleep(for: .seconds(pollInterval))
                guard !Task.isCancelled, isForeground else { return }
                let poll = try await client.pollQR(mode: mode, sessionId: started.sessionId)
                guard !Task.isCancelled else { return }
                if !poll.qrUrl.isEmpty {
                    let nextURL = poll.qrUrl
                    let refreshed = await Task.detached(priority: .userInitiated) {
                        Self.renderQRImage(from: nextURL)
                    }.value
                    if let refreshed {
                        qrCGImage = refreshed
                    }
                }
                if poll.slowDown {
                    pollInterval = min(pollInterval + 5, 30)
                    qrPollIntervalSec = pollInterval
                }
                switch poll.status {
                case "confirmed":
                    await store.refreshAuthAndSettings()
                    store.showToast("\(mode.displayName) 登录成功")
                    dismiss()
                    return
                case "scanned":
                    statusText = "已扫码，请在手机上确认登录…"
                case "expired", "failed":
                    statusText = poll.message.isEmpty ? "二维码已过期，请重新获取" : poll.message
                    canRetry = true
                    return
                default:
                    break
                }
            }
        } catch {
            if !Task.isCancelled && isForeground {
                statusText = error.localizedDescription
                canRetry = true
            }
        }
    }

    private static func copyToClipboard(_ text: String) {
        #if os(macOS)
        NSPasteboard.general.clearContents()
        NSPasteboard.general.setString(text, forType: .string)
        #elseif canImport(UIKit)
        UIPasteboard.general.string = text
        #endif
    }

    private nonisolated static func renderQRImage(from string: String) -> CGImage? {
        let trimmed = string.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else { return nil }
        if trimmed.lowercased().hasPrefix("data:image/"),
           let comma = trimmed.firstIndex(of: ",") {
            let base64 = String(trimmed[trimmed.index(after: comma)...])
            if let data = Data(base64Encoded: base64, options: .ignoreUnknownCharacters),
               let source = CGImageSourceCreateWithData(data as CFData, nil),
               let image = CGImageSourceCreateImageAtIndex(source, 0, nil) {
                return image
            }
            return nil
        }
        let filter = CIFilter.qrCodeGenerator()
        filter.message = Data(trimmed.utf8)
        filter.correctionLevel = "M"
        guard let output = filter.outputImage else { return nil }
        let scaled = output.transformed(by: CGAffineTransform(scaleX: 8, y: 8))
        // Use a local software CIContext so one-off QR generation never retains
        // a 15–30 MB Metal context for the entire process lifetime.
        let context = CIContext(options: [.useSoftwareRenderer: true])
        return context.createCGImage(scaled, from: scaled.extent)
    }
}

struct CookieImportSheet: View {
    @Environment(AppStore.self) private var store
    @Environment(\.dismiss) private var dismiss

    let mode: AppleMode
    var embeddedInNavigationStack: Bool = false
    @State private var cookieText = ""

    var body: some View {
        Group {
            if embeddedInNavigationStack {
                cookieBody
            } else {
                NavigationStack {
                    cookieBody
                        .toolbar {
                            ToolbarItem(placement: .cancellationAction) {
                                Button("取消") { dismiss() }
                            }
                        }
                }
            }
        }
        #if os(macOS)
        .frame(minWidth: 420, minHeight: 280)
        #endif
    }

    private var cookieBody: some View {
        VStack(alignment: .leading, spacing: 12) {
            Text("粘贴 \(mode.displayName) 的完整 Cookie 字符串（仅加密保存在本机私有目录）。")
                .font(.subheadline)
                .foregroundStyle(.secondary)
            TextEditor(text: $cookieText)
                .font(.system(.body, design: .monospaced))
                .autocorrectionDisabled()
                #if os(iOS)
                .textInputAutocapitalization(.never)
                #endif
                .frame(minHeight: 140)
                .overlay(RoundedRectangle(cornerRadius: 8).strokeBorder(Color.appHairline))
        }
        .padding(20)
        .navigationTitle("导入 Cookie")
        #if os(iOS)
        .navigationBarTitleDisplayMode(.inline)
        #endif
        .toolbar {
            ToolbarItem(placement: .confirmationAction) {
                Button("导入") {
                    Task {
                        guard let client = store.client else { return }
                        do {
                            _ = try await client.importAuth(mode: mode, cookieHeader: cookieText.trimmingCharacters(in: .whitespacesAndNewlines))
                            await store.refreshAuthAndSettings()
                            store.showToast("Cookie 导入成功")
                            dismiss()
                        } catch {
                            store.showToast(error.localizedDescription)
                        }
                    }
                }
                .disabled(cookieText.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
            }
        }
    }
}

#if os(iOS)
struct AccountModeDetailView: View {
    @Environment(AppStore.self) private var store
    @Environment(\.colorScheme) private var scheme

    let mode: AppleMode
    @State private var confirmLogout = false

    private var status: CoreAuthState? {
        store.authStatus.modes[mode.rawValue]
    }

    var body: some View {
        Form {
            Section("当前状态") {
                if let status, status.signedIn {
                    LabeledContent("状态") {
                        Label(status.account.isEmpty ? "已登录" : status.account, systemImage: "checkmark.circle.fill")
                            .foregroundStyle(Color.semanticSuccess(for: scheme))
                    }
                } else {
                    LabeledContent("状态", value: "未登录")
                }
            }

            Section("账号操作") {
                if let status, status.signedIn {
                    Button("退出登录", role: .destructive) {
                        confirmLogout = true
                    }
                    .confirmationDialog("退出 \(mode.displayName) 登录？", isPresented: $confirmLogout, titleVisibility: .visible) {
                        Button("退出登录", role: .destructive) {
                            Task {
                                do {
                                    try await store.client?.logout(mode: mode)
                                    await store.refreshAuthAndSettings()
                                    store.showToast("已退出 \(mode.displayName) 登录")
                                } catch {
                                    store.showToast(error.localizedDescription)
                                }
                            }
                        }
                        Button("取消", role: .cancel) {}
                    } message: {
                        Text("退出后需要重新登录才能同步云端记录和收藏。")
                    }
                } else {
                    if mode != .fanqie {
                        NavigationLink {
                            PureGoQRLoginSheet(mode: mode, embeddedInNavigationStack: true)
                        } label: {
                            Label("扫码登录", systemImage: "qrcode")
                        }
                    }
                    if mode == .fanqie || (status?.canSms ?? false) {
                        NavigationLink {
                            PureGoSMSLoginSheet(mode: mode, embeddedInNavigationStack: true)
                        } label: {
                            Label("短信登录", systemImage: "message")
                        }
                    }
                    if mode == .fanqie || (status?.canImport ?? false) {
                        NavigationLink {
                            CookieImportSheet(mode: mode, embeddedInNavigationStack: true)
                        } label: {
                            Label("导入 Cookie", systemImage: "key.horizontal")
                        }
                    }
                }
            }
        }
        .navigationTitle(mode.displayName)
        .navigationBarTitleDisplayMode(.inline)
    }
}
#endif

struct PureGoSMSLoginSheet: View {
    @Environment(AppStore.self) private var store
    @Environment(\.colorScheme) private var scheme
    @Environment(\.dismiss) private var dismiss

    let mode: AppleMode
    var embeddedInNavigationStack: Bool = false
    @State private var mobile = ""
    @State private var code = ""
    @State private var sending = false
    @State private var verifying = false
    @State private var codeSent = false
    @State private var cooldown = 0
    @State private var statusText = "输入手机号获取官方短信验证码登录。"
    @State private var errorText: String?
    @State private var captchaRequired = false
    @State private var cooldownTask: Task<Void, Never>?

    var body: some View {
        Group {
            if embeddedInNavigationStack {
                smsBody
            } else {
                NavigationStack {
                    smsBody
                        .toolbar {
                            ToolbarItem(placement: .cancellationAction) {
                                Button("取消") { dismiss() }
                            }
                        }
                }
            }
        }
        #if os(macOS)
        .frame(minWidth: 420, minHeight: 300)
        #endif
    }

    private var smsBody: some View {
        Form {
            Section("手机号") {
                HStack(spacing: 10) {
                    TextField("11 位手机号（境外如 +886 0912345678）", text: $mobile)
                        #if os(iOS)
                        .keyboardType(.phonePad)
                        .textContentType(.telephoneNumber)
                        #endif
                    Button(sendButtonTitle) {
                        Task { await sendCode() }
                    }
                    .buttonStyle(.bordered)
                    .disabled(sending || verifying || cooldown > 0 || mobile.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
                }
            }

            Section("短信验证码") {
                TextField("4~8 位数字验证码", text: $code)
                    #if os(iOS)
                    .keyboardType(.numberPad)
                    .textContentType(.oneTimeCode)
                    #endif
            }

            Section {
                if let errorText, !errorText.isEmpty {
                    Text(errorText)
                        .font(.subheadline)
                        .foregroundStyle(captchaRequired ? Color.semanticWarning(for: scheme) : Color.semanticError(for: scheme))
                } else {
                    Text(statusText)
                        .font(.subheadline)
                        .foregroundStyle(.secondary)
                }
                if captchaRequired {
                    Text(mode == .hongguo ? "提示：触发安全滑块风控时，可改用「扫码登录」或在桌面端登录。" : "提示：触发安全滑块风控时，可先在桌面端登录或改用「导入 Cookie」。")
                        .font(.caption)
                        .foregroundStyle(.secondary)
                }
            }
        }
        .navigationTitle("短信登录 \(mode.displayName)")
        #if os(iOS)
        .navigationBarTitleDisplayMode(.inline)
        #endif
        .toolbar {
            ToolbarItem(placement: .confirmationAction) {
                Button(verifying ? "登录中…" : "验证并登录") {
                    Task { await verifyCode() }
                }
                .disabled(sending || verifying || code.trimmingCharacters(in: .whitespacesAndNewlines).count < 4)
            }
        }
        .onDisappear {
            cooldownTask?.cancel()
            cooldownTask = nil
        }
    }

    private var sendButtonTitle: String {
        if sending { return "发送中…" }
        if cooldown > 0 { return "\(cooldown)s 后重发" }
        return codeSent ? "重新发送" : "获取验证码"
    }

    private func startCooldown(_ seconds: Int) {
        guard seconds > 0 else { return }
        cooldown = max(cooldown, seconds)
        cooldownTask?.cancel()
        cooldownTask = Task {
            while !Task.isCancelled && cooldown > 0 {
                try? await Task.sleep(for: .seconds(1))
                guard !Task.isCancelled else { break }
                cooldown = max(0, cooldown - 1)
            }
        }
    }

    private func sendCode() async {
        guard let client = store.client else {
            errorText = "本机服务尚未就绪"
            return
        }
        sending = true
        errorText = nil
        captchaRequired = false
        defer { sending = false }

        do {
            let res = try await client.sendSMSCode(mode: mode, mobile: mobile.trimmingCharacters(in: .whitespacesAndNewlines))
            if res.retrySeconds > 0 {
                startCooldown(res.retrySeconds)
            }
            if res.success {
                codeSent = true
                if !res.maskedMobile.isEmpty {
                    statusText = "验证码已发送至 \(res.maskedMobile)，请查收短信"
                } else {
                    statusText = res.notice.isEmpty ? "验证码已发送，请查收短信" : res.notice
                }
            } else {
                captchaRequired = res.captchaRequired
                errorText = res.notice.isEmpty ? "发送验证码失败，请稍后重试" : res.notice
            }
        } catch {
            errorText = error.localizedDescription
        }
    }

    private func verifyCode() async {
        guard let client = store.client else {
            errorText = "本机服务尚未就绪"
            return
        }
        verifying = true
        errorText = nil
        captchaRequired = false
        defer { verifying = false }

        do {
            let res = try await client.verifySMSCode(mode: mode, code: code.trimmingCharacters(in: .whitespacesAndNewlines))
            if res.retrySeconds > 0 {
                startCooldown(res.retrySeconds)
            }
            if res.success {
                await store.refreshAuthAndSettings()
                let account = res.auth?.account ?? ""
                store.showToast(account.isEmpty ? "\(mode.displayName) 已登录" : "\(mode.displayName) 已登录：\(account)")
                dismiss()
            } else {
                captchaRequired = res.captchaRequired
                if res.errorCode == 1203 {
                    code = ""
                }
                errorText = res.notice.isEmpty ? "验证码校验失败，请重试" : res.notice
            }
        } catch {
            errorText = error.localizedDescription
        }
    }
}
