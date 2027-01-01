import Mobile
import SwiftUI
import WebKit

/// A window onto the Go program, which does all the work on this device.
@main
struct MashmellowApp: App {
    var body: some Scene {
        WindowGroup { Root().ignoresSafeArea().preferredColorScheme(.dark) }
    }
}

struct Root: View {
    private let started = Result { try start() }

    var body: some View {
        switch started {
        case .success(let url): Window(url: url)
        case .failure(let e): Text("Mashmellow could not start: \(e.localizedDescription)").padding()
        }
    }
}

private func start() throws -> URL {
    let dir = try FileManager.default.url(for: .applicationSupportDirectory, in: .userDomainMask, appropriateFor: nil, create: true).appendingPathComponent("vaults")
    var error: NSError?
    let address = MobileStart(dir.path, UIDevice.current.name, &error)
    if let error { throw error }
    guard let url = URL(string: address) else { throw URLError(.badURL) }
    return url
}

struct Window: UIViewRepresentable {
    let url: URL

    func makeCoordinator() -> Guide { Guide(url: url) }

    func makeUIView(context: Context) -> WKWebView {
        let web = WKWebView()
        web.navigationDelegate = context.coordinator
        web.isOpaque = false
        web.backgroundColor = UIColor(red: 0.1, green: 0.094, blue: 0.125, alpha: 1)
        web.scrollView.bounces = false
        web.load(URLRequest(url: url))
        return web
    }

    func updateUIView(_ web: WKWebView, context: Context) {}
}

final class Guide: NSObject, WKNavigationDelegate, WKDownloadDelegate {
    private let url: URL
    private var saved: URL?

    init(url: URL) { self.url = url }

    func webView(_ web: WKWebView, decidePolicyFor action: WKNavigationAction, decisionHandler: @escaping (WKNavigationActionPolicy) -> Void) {
        let to = action.request.url
        guard to?.host == url.host, to?.port == url.port else { return decisionHandler(.cancel) }
        decisionHandler(action.shouldPerformDownload ? .download : .allow)
    }

    func webView(_ web: WKWebView, decidePolicyFor response: WKNavigationResponse, decisionHandler: @escaping (WKNavigationResponsePolicy) -> Void) {
        decisionHandler(response.canShowMIMEType ? .allow : .download)
    }

    func webView(_ web: WKWebView, navigationAction: WKNavigationAction, didBecome download: WKDownload) { download.delegate = self }
    func webView(_ web: WKWebView, navigationResponse: WKNavigationResponse, didBecome download: WKDownload) { download.delegate = self }

    // The program's port comes back a moment after the app returns to the front.
    func webView(_ web: WKWebView, didFailProvisionalNavigation navigation: WKNavigation!, withError error: Error) {
        DispatchQueue.main.asyncAfter(deadline: .now() + 1) { web.load(URLRequest(url: self.url)) }
    }

    func webViewWebContentProcessDidTerminate(_ web: WKWebView) { web.load(URLRequest(url: url)) }

    func download(_ download: WKDownload, decideDestinationUsing response: URLResponse, suggestedFilename: String, completionHandler: @escaping (URL?) -> Void) {
        let dir = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        try? FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
        saved = dir.appendingPathComponent(suggestedFilename)
        completionHandler(saved)
    }

    func downloadDidFinish(_ download: WKDownload) {
        guard let saved, let scene = UIApplication.shared.connectedScenes.first as? UIWindowScene, let top = scene.windows.first?.rootViewController else { return }
        let share = UIActivityViewController(activityItems: [saved], applicationActivities: nil)
        share.popoverPresentationController?.sourceView = top.view
        top.present(share, animated: true)
    }
}
