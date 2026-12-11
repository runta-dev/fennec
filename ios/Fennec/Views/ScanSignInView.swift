import AVFoundation
import CoreImage
import PhotosUI
import SwiftUI

/// Native sign-in choices, with QR pairing available on demand.
struct ScanSignInView: View {
    @Environment(RuntaAuth.self) private var auth
    @Environment(AppModel.self) private var app
    @Environment(\.colorScheme) private var colorScheme
    @State private var apple = AppleSignIn()
    @State private var web = WebSignIn()
    @State private var photo: PhotosPickerItem?
    @State private var notice: String?
    @State private var camera = CameraAccess.unknown
    @State private var mode = "choices"
    @State private var email = ""
    @State private var code = ""
    @State private var resendAt = Date.distantPast
    @State private var showDetail = false
    /// App Review's address was entered: no code was sent (ReviewDemo).
    @State private var reviewCode = false

    var body: some View {
        ZStack {
            (mode == "scan" ? Color.black : Theme.bg).ignoresSafeArea()
            if mode == "scan", camera == .granted {
                QRScannerView { scanned($0) }.ignoresSafeArea()
            }
            if mode == "scan" { Reticle().frame(width: 220, height: 220).offset(y: -40) }
            VStack(spacing: 0) {
                topBar
                if let notice = notice ?? failure {
                    VStack(spacing: 6) {
                        Label { Text(notice) } icon: { Image(systemName: "exclamationmark.circle").regularIconWeight() }
                            .font(.system(size: 14, weight: .medium))
                            .fixedSize(horizontal: false, vertical: true)
                            .padding(14).frame(minHeight: 36)
                            .glassEffect(.regular, in: RoundedRectangle(cornerRadius: 16))
                        // What the provider said, for a screenshot; tap to show.
                        if notice == failure, let detail = auth.failureDetail {
                            if showDetail {
                                Text("\(detail)\n\(Telemetry.shared.diagnosticSummary)").font(.system(size: 12, design: .monospaced)).foregroundStyle(Theme.fg3)
                                    .multilineTextAlignment(.center).textSelection(.enabled).padding(.horizontal, 32)
                                    .accessibilityIdentifier("sign-in-error-detail")
                            } else {
                                Text(L10n.text("ios.error_details")).font(.system(size: 12)).foregroundStyle(Theme.fg3)
                            }
                        }
                    }
                    .onTapGesture { withAnimation { showDetail.toggle() } }
                    .accessibilityElement(children: .contain)
                    .accessibilityIdentifier("sign-in-error")
                    .padding(.top, 10)
                    .transition(.opacity)
                }
                Spacer()
                if auth.pairing && auth.isAuthorizing { waitingPanel }
                else if mode == "scan" { scanPanel }
                else {
                    Image("fox").resizable().scaledToFit().frame(width: 72, height: 72)
                    Text(L10n.text("ios.welcome"))
                        .font(.system(size: 28, weight: .medium)).padding(.top, 20)
                    Spacer()
                    if mode == "email" { emailPanel } else { choicesPanel }
                    #if DEBUG || PERF_BENCHMARK
                    if PerfLaunchConfig.startSignedOut {
                        Button("Continue benchmark sign-in") { app.enterPerfFixture() }
                            .accessibilityIdentifier("perf-complete-login")
                            .padding(.top, 8)
                    }
                    #endif
                    Link(L10n.text("ios.privacy_policy"), destination: PrivacyPolicy.url)
                        .font(.system(size: 13)).foregroundStyle(Theme.fg3)
                        .frame(minHeight: 44).padding(.top, 12)
                        .accessibilityIdentifier("privacy-policy")
                    Spacer().frame(height: 36)
                }
            }
            .foregroundStyle(mode == "scan" ? .white : Theme.fg)
        }
        .task(id: mode) { if mode == "scan" { camera = await CameraAccess.request() } }
        .onChange(of: photo) { _, item in Task { await importPhoto(item) } }
        .onChange(of: auth.verificationURL) { _, url in
            if let url {
                let epoch = auth.epoch
                web.start(url, onCallback: { auth.handleCallback($0, epoch: epoch) },
                          onInvalid: { auth.rejectCallback($0) }, onFailure: { auth.windowFailed($0) },
                          onCancel: { auth.cancelSignIn() })
            } else { web.finish() }
        }
        .onChange(of: auth.isAuthorizing) { _, authorizing in
            if !authorizing { apple.finish() }
        }
        .onDisappear { web.finish(); apple.finish() }
    }

    private var failure: String? {
        if case .failed(let message) = auth.status { return message }
        return nil
    }

    private var topBar: some View {
        ZStack {
            HStack(spacing: 8) {
                FoxMark(size: 26).environmentSwitchGesture()
                Text("Fennec").font(.system(size: 17, weight: .semibold))
                EnvironmentBadge(environment: app.environment)
            }
            HStack {
                if mode != "choices" {
                    Button { auth.cancelSignIn(); mode = "choices"; code = ""; reviewCode = false } label: {
                        Image(systemName: "chevron.left").regularIconWeight().frame(width: 44, height: 44)
                    }.accessibilityLabel(L10n.text("ios.back"))
                }
                Spacer()
                if mode == "scan" { PhotosPicker(selection: $photo, matching: .images) {
                    Image(systemName: "photo.on.rectangle").regularIconWeight().font(.system(size: 17, weight: .medium))
                        .frame(width: 44, height: 44)
                }
                .glassEffect(.regular.interactive(), in: Circle())
                .accessibilityLabel(L10n.text("ios.choose_photo"))
                }
            }
        }
        .padding(.horizontal, 16)
        .padding(.top, 8)
    }

    private var scanPanel: some View {
        VStack(spacing: 10) {
            Text(L10n.text("ios.scan_mac")).font(.system(size: 18, weight: .semibold)).lineLimit(1)
            Label { Text(L10n.text("ui.get_fennec_ios_app")) } icon: { Image(systemName: "laptopcomputer").regularIconWeight() }
                .font(.system(size: 13)).padding(.horizontal, 11).frame(height: 28)
                .background(Theme.surface2, in: Capsule())
            if camera == .denied {
                Button(L10n.text("ios.camera_settings")) {
                    if let url = URL(string: UIApplication.openSettingsURLString) { UIApplication.shared.open(url) }
                }
                .font(.system(size: 14, weight: .medium))
            }
            if auth.isAuthorizing {
                Button(L10n.text("ui.cancel_sign_in")) { auth.cancelSignIn() }
                    .font(.system(size: 14, weight: .medium))
            }
        }
        .frame(maxWidth: .infinity)
        .padding(.top, 20).padding(.bottom, 24)
        .signInPanel()
    }

    private var choicesPanel: some View {
        VStack(spacing: 12) {
            Button { apple.start(auth: auth) } label: {
                HStack(spacing: 8) {
                    Image("auth-apple").renderingMode(.template).resizable().scaledToFit()
                        .frame(width: 20, height: 24).accessibilityHidden(true)
                    Text(L10n.text("ios.apple_signin")).font(.system(size: 19, weight: .medium))
                }
                .foregroundStyle(colorScheme == .dark ? Color.black : Color.white)
                .frame(maxWidth: .infinity).frame(height: 54)
                .background(colorScheme == .dark ? Color.white : Color.black, in: RoundedRectangle(cornerRadius: 16))
            }
            .disabled(auth.isAuthorizing)
            .accessibilityIdentifier("sign-in-with-apple")
            loginButton(L10n.text("ios.google_signin"), asset: "auth-google", method: "google")
            loginButton(L10n.text("ios.github_signin"), asset: "auth-github", method: "github")
            Button { mode = "scan" } label: { loginLabel(L10n.text("ios.scan"), symbol: "qrcode.viewfinder") }
                .disabled(auth.isAuthorizing)
            Button { mode = "email" } label: {
                Text(L10n.text("ios.email_signin"))
                    .font(.system(size: 15, weight: .medium))
                    .foregroundStyle(Theme.fg2)
                    .frame(minHeight: 44)
            }
            .disabled(auth.isAuthorizing)
            .padding(.top, 8)
            if auth.isAuthorizing {
                ProgressView().padding(.top, 8)
                Button(L10n.text("ui.cancel_sign_in")) { auth.cancelSignIn() }
            }
        }.buttonStyle(.plain).padding(.horizontal, 32)
    }

    private func loginButton(_ title: String, asset: String, method: String) -> some View {
        Button { auth.signIn(method: method) } label: {
            HStack(spacing: 12) {
                Image(asset).resizable().scaledToFit().frame(width: 22, height: 22)
                Text(title).font(.system(size: 16, weight: .medium))
            }.frame(maxWidth: .infinity, minHeight: 54)
                .background(Theme.surface, in: RoundedRectangle(cornerRadius: 16))
        }.disabled(auth.isAuthorizing).accessibilityIdentifier("login-" + method)
    }

    private func loginLabel(_ title: String, symbol: String? = nil) -> some View {
        Group {
            if let symbol { Label { Text(title) } icon: { Image(systemName: symbol).regularIconWeight() } }
            else { Text(title) }
        }.font(.system(size: 16, weight: .medium))
            .frame(maxWidth: .infinity, minHeight: 54)
            .background(Theme.surface, in: RoundedRectangle(cornerRadius: 16))
    }

    private var emailPanel: some View {
        VStack(spacing: 16) {
            TextField(L10n.text("ios.email_address"), text: $email)
                .keyboardType(.emailAddress).textContentType(.emailAddress)
                .textInputAutocapitalization(.never).autocorrectionDisabled()
                .padding(16).background(Theme.surface, in: RoundedRectangle(cornerRadius: 16))
                .disabled(auth.isAuthorizing || reviewCode)
                .accessibilityIdentifier("login-email-address")
            if auth.emailCode || reviewCode {
                Text(L10n.text("ios.enter_email_code")).font(.subheadline).foregroundStyle(Theme.fg2)
                TextField(L10n.text("ios.verification_code"), text: $code)
                    .keyboardType(.numberPad).textContentType(.oneTimeCode)
                    .padding(16).background(Theme.surface, in: RoundedRectangle(cornerRadius: 16))
                    .accessibilityIdentifier("login-email-code")
                if auth.emailError { Text(L10n.text("ios.invalid_email_code")).foregroundStyle(Theme.danger) }
                Button {
                    dismissKeyboardWithoutAnimation()
                    if reviewCode { app.enterReviewDemo() } else { auth.verifyEmail(code) }
                } label: { loginLabel(L10n.text("ios.verify_code"), symbol: "arrow.right") }
                    .keepsKeyboard()
                    .disabled(!reviewCode && (code.count < 6 || auth.emailVerifying))
                    .accessibilityIdentifier("login-email-verify")
                TimelineView(.periodic(from: .now, by: 1)) { context in
                    Button(L10n.text("ios.resend_code")) {
                        if !reviewCode { auth.restartEmail(email) }
                        resendAt = .now.addingTimeInterval(60)
                        code = ""
                    }.disabled(context.date < resendAt || auth.emailVerifying)
                }
            } else {
                Button {
                    if ReviewDemo.matches(email) { reviewCode = true } else { auth.signInEmail(email) }
                    resendAt = .now.addingTimeInterval(60)
                } label: { loginLabel(L10n.text("ios.send_code")) }
                    .disabled(email.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty || auth.isAuthorizing)
            }
            if auth.isAuthorizing && (!auth.emailCode || auth.emailVerifying) { ProgressView() }
        }.buttonStyle(.plain).padding(.horizontal, 32)
    }

    private var waitingPanel: some View {
        PairingWaitPanel(pollError: auth.pollError) { auth.cancelSignIn() }
    }

    private func scanned(_ value: String) {
        guard !auth.isAuthorizing else { return }
        show(app.signIn(pairing: value))
    }

    private func importPhoto(_ item: PhotosPickerItem?) async {
        guard let item, let data = try? await item.loadTransferable(type: Data.self) else { return }
        photo = nil
        guard let code = QRDecoder.firstCode(in: data) else {
            show(L10n.text("ios.no_qr"))
            return
        }
        scanned(code)
    }

    private func show(_ message: String?) {
        guard let message else { return }
        withAnimation { notice = message }
        Task {
            try? await Task.sleep(for: .seconds(3))
            withAnimation { if notice == message { notice = nil } }
        }
    }
}

private extension View {
    /// The bottom panel of the scan and waiting states. Glass over the camera
    /// took its brightness from whatever the camera saw, so white text on it
    /// could not be read over a bright screen (FEN-1282). An opaque surface
    /// with the app's own text colors reads the same over any picture, in
    /// light and dark (Theme.fg on Theme.surface is over 15:1, Theme.fg2 5:1).
    func signInPanel() -> some View {
        foregroundStyle(Theme.fg)
            .background(Theme.surface, in: RoundedRectangle(cornerRadius: 30, style: .continuous))
            .overlay(RoundedRectangle(cornerRadius: 30, style: .continuous).strokeBorder(Theme.line, lineWidth: 1))
            .padding(.horizontal, 10)
    }
}

/// Shown after a scan while the Mac's browser approves. A wait that goes on
/// says what to do next instead of only spinning (FEN-1282): where the
/// approval page is, or that Runta is not answering.
private struct PairingWaitPanel: View {
    let pollError: String?
    let cancel: () -> Void
    /// The approval has not come for a while: the page may be closed or hidden.
    @State private var slow = false
    /// pollError once it has lasted; a short blip shows nothing.
    @State private var trouble: String?

    var body: some View {
        VStack(spacing: 10) {
            ProgressView().tint(Theme.fg2)
            Text(L10n.text("ios.approve_mac")).font(.system(size: 18, weight: .semibold))
            Text(detail).font(.system(size: 14)).foregroundStyle(Theme.fg2)
                .multilineTextAlignment(.center).fixedSize(horizontal: false, vertical: true)
                .padding(.horizontal, 16)
                .accessibilityIdentifier("pairing-wait-detail")
            Button(L10n.text("ui.cloud_cancel")) { cancel() }
                .font(.system(size: 14, weight: .medium))
                .padding(.top, 6)
        }
        .frame(maxWidth: .infinity)
        .padding(.top, 22).padding(.bottom, 24)
        .signInPanel()
        .task {
            try? await Task.sleep(for: .seconds(20))
            if !Task.isCancelled { withAnimation { slow = true } }
        }
        .task(id: pollError) {
            guard let pollError else { withAnimation { trouble = nil }; return }
            try? await Task.sleep(for: .seconds(10))
            if !Task.isCancelled { withAnimation { trouble = pollError } }
        }
    }

    private var detail: String {
        switch trouble {
        case "network": return L10n.text("ios.pairing_no_network")
        case "server": return L10n.text("ios.pairing_no_response")
        default:
            let step = L10n.text("ui.authorize_in_browser")
            return slow ? step + "\n" + L10n.text("ios.pairing_open_again") : step
        }
    }
}

enum CameraAccess {
    case unknown, granted, denied

    static func request() async -> CameraAccess {
        switch AVCaptureDevice.authorizationStatus(for: .video) {
        case .authorized: return .granted
        case .notDetermined: return await AVCaptureDevice.requestAccess(for: .video) ? .granted : .denied
        default: return .denied
        }
    }
}

enum QRDecoder {
    static func firstCode(in data: Data) -> String? {
        guard let image = CIImage(data: data),
              let detector = CIDetector(ofType: CIDetectorTypeQRCode, context: nil, options: [CIDetectorAccuracy: CIDetectorAccuracyHigh]) else { return nil }
        return detector.features(in: image).compactMap { ($0 as? CIQRCodeFeature)?.messageString }.first
    }
}

/// Corner brackets in Runta orange.
private struct Reticle: View {
    var body: some View {
        GeometryReader { geometry in
            let size = geometry.size.width, arm: CGFloat = 36
            Path { path in
                for (x, y, dx, dy) in [(0.0, 0.0, 1.0, 1.0), (size, 0, -1, 1), (0, size, 1, -1), (size, size, -1, -1)] {
                    path.move(to: CGPoint(x: x, y: y + dy * arm))
                    path.addLine(to: CGPoint(x: x, y: y))
                    path.addLine(to: CGPoint(x: x + dx * arm, y: y))
                }
            }
            .stroke(Theme.accent, style: StrokeStyle(lineWidth: 4, lineCap: .round, lineJoin: .round))
        }
        .accessibilityHidden(true)
    }
}

/// Live camera preview that reports QR codes.
struct QRScannerView: UIViewRepresentable {
    var onCode: (String) -> Void

    func makeCoordinator() -> Coordinator { Coordinator(onCode: onCode) }

    func makeUIView(context: Context) -> PreviewView {
        let view = PreviewView()
        let session = context.coordinator.session
        view.previewLayer.session = session
        view.previewLayer.videoGravity = .resizeAspectFill
        guard let device = AVCaptureDevice.default(for: .video),
              let input = try? AVCaptureDeviceInput(device: device), session.canAddInput(input) else { return view }
        session.addInput(input)
        let output = AVCaptureMetadataOutput()
        if session.canAddOutput(output) {
            session.addOutput(output)
            output.setMetadataObjectsDelegate(context.coordinator, queue: .main)
            output.metadataObjectTypes = [.qr]
        }
        DispatchQueue.global(qos: .userInitiated).async { session.startRunning() }
        return view
    }

    func updateUIView(_ view: PreviewView, context: Context) {}

    static func dismantleUIView(_ view: PreviewView, coordinator: Coordinator) {
        let session = coordinator.session
        DispatchQueue.global(qos: .userInitiated).async { session.stopRunning() }
    }

    final class Coordinator: NSObject, AVCaptureMetadataOutputObjectsDelegate {
        let session = AVCaptureSession()
        let onCode: (String) -> Void
        private var last: (String, Date)?
        init(onCode: @escaping (String) -> Void) { self.onCode = onCode }

        func metadataOutput(_ output: AVCaptureMetadataOutput, didOutput objects: [AVMetadataObject], from connection: AVCaptureConnection) {
            guard let value = (objects.first as? AVMetadataMachineReadableCodeObject)?.stringValue else { return }
            // The same code stays in view for many frames; report it once every few seconds.
            if let last, last.0 == value, Date().timeIntervalSince(last.1) < 4 { return }
            last = (value, Date())
            UIImpactFeedbackGenerator(style: .light).impactOccurred()
            onCode(value)
        }
    }

    final class PreviewView: UIView {
        override class var layerClass: AnyClass { AVCaptureVideoPreviewLayer.self }
        var previewLayer: AVCaptureVideoPreviewLayer { layer as! AVCaptureVideoPreviewLayer }
    }
}
