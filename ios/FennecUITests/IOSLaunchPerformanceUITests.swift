import XCTest

/// Out-of-process iOS Simulator launch and sign-in transition benchmarks (FEN-649).
/// Measures real cold start, warm start (background -> foreground), and post-login
/// first screen latency against a real-account-scale fixture.
///
/// Outputs JSON to FENNEC_IOS_LAUNCH_PERF_OUT
/// (default: /tmp/fennec-ios-perf/launch-bench.json).
final class IOSLaunchPerformanceUITests: XCTestCase {
    private var coldStartWallSamples: [Double] = []
    private var coldStartPreAppInitSamples: [Double] = []
    private var cacheLoadSamples: [Double] = []
    private var cacheContents: [String: Int] = [:]
    private var warmStartWallSamples: [Double] = []
    private var loginWallSamples: [Double] = []
    private var loginTapToReadySamples: [Double] = []
    /// Build reported by every probe marker; must match how this bundle was built.
    private var markerBuilds: Set<String> = []
    private static let defaultFixturePath = "/tmp/fennec-ios-perf/fixture.json"
    private static let defaultOutputPath = "/tmp/fennec-ios-perf/launch-bench.json"

    override func setUp() {
        continueAfterFailure = false
    }

    /// FEN-1093: budgets are judged on a release build (`-configuration Release`
    /// with `PERF_BENCHMARK`). A Debug build loads `Fennec.debug.dylib`
    /// (`ENABLE_DEBUG_DYLIB`) and runs unoptimized code, which adds seconds
    /// before `FennecApp.init`, so its launch numbers keep their names with a
    /// `_debug` suffix as diagnostics and never feed a budget.
    #if DEBUG
    private static let build = "debug"
    private static let suffix = "_debug"
    #else
    private static let build = "release"
    private static let suffix = ""
    #endif

    func testLaunchAndLoginBenchmarks() throws {
        let iterations = Int(ProcessInfo.processInfo.environment["FENNEC_IOS_LAUNCH_ITERATIONS"] ?? "") ?? 5
        var metrics: [String: [Double]] = [:]
        func name(_ metric: String) -> String {
            "ios.\(metric)\(Self.suffix)_ms"
        }

        let cachedFirst = ProcessInfo.processInfo.environment["FENNEC_IOS_CACHED_FIRST"] == "1"
        try prepareCache()
        if cachedFirst {
            metrics[name("cold_start_cached")] = try measureColdStart(iterations: iterations, cached: true)
        }
        metrics[name("cold_start")] = try measureColdStart(iterations: iterations)
        if !cachedFirst {
            metrics[name("cold_start_cached")] = try measureColdStart(iterations: iterations, cached: true)
        }
        metrics[name("load_cache")] = cacheLoadSamples
        metrics[name("cold_start_xctest_wall")] = coldStartWallSamples
        metrics[name("cold_start_pre_app_init")] = coldStartPreAppInitSamples
        metrics[name("warm_start")] = try measureWarmStart(iterations: iterations)
        metrics[name("warm_start_xctest_wall")] = warmStartWallSamples
        metrics[name("post_login_first_screen")] = try measurePostLoginFirstScreen(iterations: iterations)
        metrics[name("post_login_first_screen_xctest_wall")] = loginWallSamples
        metrics[name("post_login_tap_to_ready")] = loginTapToReadySamples
        XCTAssertEqual(markerBuilds, [Self.build], "the app and the test bundle were built differently")

        try writeReport(metrics: metrics)
    }

    /// Reads a probe marker. The probe writes it two display-link ticks after
    /// the screen is ready, which can be just after XCTest sees the element.
    private func readMarker(_ url: URL) throws -> [String: Any] {
        let deadline = Date().addingTimeInterval(5)
        while !FileManager.default.fileExists(atPath: url.path), Date() < deadline {
            Thread.sleep(forTimeInterval: 0.02)
        }
        let marker = try XCTUnwrap(try JSONSerialization.jsonObject(with: Data(contentsOf: url)) as? [String: Any])
        markerBuilds.insert(marker["build"] as? String ?? "unknown")
        return marker
    }

    func testKeyboardInputBenchmarks() throws {
        let directory = URL(fileURLWithPath: "/tmp/fennec-ios-perf")
        let app = XCUIApplication()
        app.launchArguments = baseLaunchArguments(signedOut: false) + ["-PerfKeyboardInput", "YES", "-appearance", "light"]
        app.launch()
        let composer = app.textViews["chat-composer"]
        XCTAssertTrue(composer.waitForExistence(timeout: 20))
        composer.tap()
        XCTAssertEqual(composer.value as? String, "")
        composer.typeText("wwww\n")
        Thread.sleep(forTimeInterval: 2)
        let message = app.staticTexts["wwww"].firstMatch
        XCTAssertTrue(message.waitForExistence(timeout: 5))
        for _ in 0..<5 {
            if message.frame.maxY <= composer.frame.minY { break }
            app.scrollViews.firstMatch.swipeUp()
        }
        XCTAssertLessThanOrEqual(message.frame.maxY, composer.frame.minY)
        try app.screenshot().pngRepresentation.write(to: directory.appendingPathComponent("input-pending-setup.png"))
        Thread.sleep(forTimeInterval: 10)
        for _ in 0..<5 {
            if message.frame.maxY <= composer.frame.minY { break }
            app.scrollViews.firstMatch.swipeUp()
        }
        XCTAssertLessThanOrEqual(message.frame.maxY, composer.frame.minY)
        let screenshot = try XCTUnwrap(app.screenshot().image.cgImage)
        let scale = CGFloat(screenshot.width) / app.frame.width
        func rectangle(_ rect: CGRect) -> [String: Double] {
            ["x": rect.minX * scale, "y": rect.minY * scale, "width": rect.width * scale, "height": rect.height * scale]
        }
        let ready: [String: Any] = ["composer": rectangle(composer.frame), "message": rectangle(message.frame), "scale": scale, "live_pending_verified": true]
        try JSONSerialization.data(withJSONObject: ready).write(to: directory.appendingPathComponent("input-ready.json"), options: .atomic)
        let done = directory.appendingPathComponent("input-done")
        let deadline = Date().addingTimeInterval(600)
        var lastVerified = -1
        let reframe = directory.appendingPathComponent("input-reframe")
        var reframed = false
        while !FileManager.default.fileExists(atPath: done.path), Date() < deadline {
            // The harness's first HID keys can show or hide the system keyboard
            // (FEN-835), moving the composer. After its warm-up it asks for the
            // frames again; answer once the layout has stopped moving.
            if !reframed, FileManager.default.fileExists(atPath: reframe.path) {
                var previous = composer.frame
                for _ in 0..<20 {
                    Thread.sleep(forTimeInterval: 0.25)
                    let current = composer.frame
                    if current == previous { break }
                    previous = current
                }
                for _ in 0..<5 {
                    if message.frame.maxY <= composer.frame.minY { break }
                    app.scrollViews.firstMatch.swipeUp()
                }
                XCTAssertLessThanOrEqual(message.frame.maxY, composer.frame.minY)
                let current: [String: Any] = ["composer": rectangle(composer.frame), "message": rectangle(message.frame), "scale": scale, "live_pending_verified": true]
                try JSONSerialization.data(withJSONObject: current).write(to: directory.appendingPathComponent("input-reframed.json"), options: .atomic)
                reframed = true
            }
            if let data = try? Data(contentsOf: directory.appendingPathComponent("input-verify.json")),
               let request = try? JSONSerialization.jsonObject(with: data) as? [String: Any],
               let sample = request["sample"] as? Int, sample > lastVerified,
               let text = request["text"] as? String {
                let sent = app.staticTexts[text].firstMatch
                XCTAssertTrue(sent.waitForExistence(timeout: 5))
                XCTAssertLessThanOrEqual(sent.frame.maxY, composer.frame.minY)
                let verified: [String: Any] = ["sample": sample, "frame": rectangle(sent.frame)]
                try JSONSerialization.data(withJSONObject: verified).write(to: directory.appendingPathComponent("input-verified.json"), options: .atomic)
                lastVerified = sample
            }
            Thread.sleep(forTimeInterval: 0.2)
        }
        XCTAssertTrue(FileManager.default.fileExists(atPath: done.path), "native input benchmark did not complete")
        XCTAssertTrue(FileManager.default.fileExists(atPath: directory.appendingPathComponent("input-bench.json").path))
        XCTAssertEqual(composer.value as? String, "")
        try app.screenshot().pngRepresentation.write(to: directory.appendingPathComponent("input-final.png"))
        app.terminate()
    }

    private func baseLaunchArguments(signedOut: Bool, cached: Bool = false, prepareCache: Bool = false) -> [String] {
        var args = ["-homeMode", "tasks", "-PerfRealisticScale", "YES", "-appLanguage", "en-US",
                    "-PerfCachedLaunch", cached ? "YES" : "NO", "-PerfPrepareCache", prepareCache ? "YES" : "NO"]
        let env = ProcessInfo.processInfo.environment
        let fixturePath = env["FENNEC_IOS_PERF_FIXTURE"] ?? Self.defaultFixturePath
        if FileManager.default.fileExists(atPath: fixturePath) {
            args += ["-PerfFixturePath", fixturePath]
        }
        if signedOut {
            args += ["-PerfStartSignedOut", "YES"]
        }
        return args
    }

    func testLongThreadOpensOnContentAndCanScrollHistory() throws {
        let fixture = try XCTUnwrap(try JSONSerialization.jsonObject(with: Data(contentsOf: URL(fileURLWithPath: Self.defaultFixturePath))) as? [String: Any])
        let metadata = try XCTUnwrap(fixture["perf_guard"] as? [String: Any])
        let workspace = try XCTUnwrap(metadata["project"] as? String)
        let numbers = try XCTUnwrap(metadata["threads"] as? [Int])
        let responses = try XCTUnwrap(fixture["responses"] as? [String: Any])
        let requests = numbers.compactMap { responses["/v1/projects/\(workspace)/requests/\($0)"] as? [String: Any] }
        let request = try XCTUnwrap(requests.max {
            (($0["messages"] as? [Any])?.count ?? 0) < (($1["messages"] as? [Any])?.count ?? 0)
        })
        let number = try XCTUnwrap(request["number"] as? Int)
        let messages = try XCTUnwrap(request["messages"] as? [[String: Any]])
        let lastID = try XCTUnwrap(messages.last?["id"] as? Int)
        XCTAssertGreaterThan(messages.count, 20)
        let app = XCUIApplication()
        app.launchArguments = baseLaunchArguments(signedOut: false)
        app.launch()
        XCTAssertTrue(app.buttons["search-requests"].waitForExistence(timeout: 20))
        app.buttons["search-requests"].tap()
        let search = app.searchFields.firstMatch
        XCTAssertTrue(search.waitForExistence(timeout: 5))
        search.tap()
        search.typeText(String(number))
        let hit = app.descendants(matching: .any)["request-\(number)"].firstMatch
        XCTAssertTrue(hit.waitForExistence(timeout: 5))
        hit.tap()
        XCTAssertTrue(app.buttons["request-menu"].waitForExistence(timeout: 5))
        let scroll = app.scrollViews["request-thread-scroll"]
        let latest = app.descendants(matching: .any)["thread-message-\(lastID)"].firstMatch
        XCTAssertTrue(latest.waitForExistence(timeout: 5))
        XCTAssertTrue(latest.frame.intersects(scroll.frame), "long thread opened on blank space")
        try app.screenshot().pngRepresentation.write(to: URL(fileURLWithPath: "/tmp/fennec-ios-perf/thread-latest.png"))
        for _ in 0..<3 { scroll.swipeDown() }
        let rows = scroll.descendants(matching: .any).matching(NSPredicate(format: "identifier BEGINSWITH %@", "thread-message-"))
        XCTAssertTrue(rows.allElementsBoundByIndex.contains { $0.identifier != "thread-message-\(lastID)" && $0.frame.intersects(scroll.frame) }, "older history is not reachable")
        try app.screenshot().pngRepresentation.write(to: URL(fileURLWithPath: "/tmp/fennec-ios-perf/thread-history.png"))
        app.terminate()
    }

    private func prepareCache() throws {
        let marker = URL(fileURLWithPath: "/tmp/fennec-ios-perf/cache-prepared")
        try? FileManager.default.removeItem(at: marker)
        let app = XCUIApplication()
        app.launchArguments = baseLaunchArguments(signedOut: false, prepareCache: true)
        app.launch()
        defer { app.terminate() }
        let deadline = Date().addingTimeInterval(30)
        while !FileManager.default.fileExists(atPath: marker.path), Date() < deadline {
            Thread.sleep(forTimeInterval: 0.05)
        }
        XCTAssertTrue(FileManager.default.fileExists(atPath: marker.path), "cache preparation failed")
        cacheContents = try XCTUnwrap(try JSONSerialization.jsonObject(with: Data(contentsOf: marker)) as? [String: Int])
        XCTAssertGreaterThan(cacheContents["requests"] ?? 0, 0)
    }

    private func measureColdStart(iterations: Int, cached: Bool = false) throws -> [Double] {
        var samples: [Double] = []
        // 1 warmup launch to warm Simulator dyld cache
        for i in 0..<(iterations + 1) {
            let app = XCUIApplication()
            app.terminate()
            app.launchArguments = baseLaunchArguments(signedOut: false, cached: cached)
            let markerURL = URL(fileURLWithPath: "/tmp/fennec-ios-perf/home-ready.json")
            try? FileManager.default.removeItem(at: markerURL)
            let start = CFAbsoluteTimeGetCurrent()
            app.launch()
            let ready = app.buttons["search-requests"].waitForExistence(timeout: 20)
            let elapsedMs = (CFAbsoluteTimeGetCurrent() - start) * 1000.0
            XCTAssertTrue(ready, "cold start did not reach interactive home screen")
            let marker = try readMarker(markerURL)
            XCTAssertEqual(marker["cached_launch"] as? Bool, cached)
            if cached { XCTAssertEqual(marker["cache_contents"] as? [String: Int], cacheContents) }
            let processStart = try XCTUnwrap(marker["process_start"] as? Double)
            XCTAssertGreaterThan(processStart, start + kCFAbsoluteTimeIntervalSince1970)
            let homeReady = try XCTUnwrap(marker["home_ready"] as? Double)
            let duration = (homeReady - (start + kCFAbsoluteTimeIntervalSince1970)) * 1000
            XCTAssertGreaterThan(duration, 0)
            let appInit = try XCTUnwrap(marker["app_init"] as? Double)
            let preAppInit = (appInit - processStart) * 1000
            XCTAssertGreaterThan(preAppInit, 0)
            print("FEN-655 cold start (\(Self.build)): launch-to-ready=\(duration)ms process-to-app-init=\(preAppInit)ms XCTest-wall=\(elapsedMs)ms")
            if i > 0 {
                samples.append(duration)
                if cached {
                    cacheLoadSamples.append(try XCTUnwrap(marker["load_cache_ms"] as? Double))
                } else {
                    coldStartWallSamples.append(elapsedMs)
                    coldStartPreAppInitSamples.append(preAppInit)
                }
            }
            app.terminate()
        }
        return samples
    }

    private func measureWarmStart(iterations: Int) throws -> [Double] {
        let app = XCUIApplication()
        app.launchArguments = baseLaunchArguments(signedOut: false)
        app.launch()
        XCTAssertTrue(app.buttons["search-requests"].waitForExistence(timeout: 20))

        var samples: [Double] = []
        let markerURL = URL(fileURLWithPath: "/tmp/fennec-ios-perf/warm-ready.json")
        for i in 0..<(iterations + 1) {
            XCUIDevice.shared.press(.home)
            // Wait until app is backgrounded so PerfWarmReadyProbe is armed.
            _ = app.wait(for: .runningBackground, timeout: 5)
            try? FileManager.default.removeItem(at: markerURL)
            let start = CFAbsoluteTimeGetCurrent()
            app.activate()
            let active = app.wait(for: .runningForeground, timeout: 10)
            let ready = app.buttons["search-requests"].waitForExistence(timeout: 10)
            let elapsedMs = (CFAbsoluteTimeGetCurrent() - start) * 1000.0
            XCTAssertTrue(active && ready, "warm start did not return to interactive home screen")
            let marker = try readMarker(markerURL)
            let warmReady = try XCTUnwrap(marker["warm_ready"] as? Double)
            let duration = (warmReady - (start + kCFAbsoluteTimeIntervalSince1970)) * 1000.0
            XCTAssertGreaterThan(duration, 0)
            print("FEN-679 warm start: activate-to-ready=\(duration)ms XCTest-wall=\(elapsedMs)ms")
            if i > 0 {
                samples.append(duration)
                warmStartWallSamples.append(elapsedMs)
            }
        }
        app.terminate()
        return samples
    }

    private func measurePostLoginFirstScreen(iterations: Int) throws -> [Double] {
        var samples: [Double] = []
        for i in 0..<(iterations + 1) {
            let app = XCUIApplication()
            app.terminate()
            app.launchArguments = baseLaunchArguments(signedOut: true)
            app.launch()
            let signInButton = app.buttons["perf-complete-login"]
            XCTAssertTrue(signInButton.waitForExistence(timeout: 15), "perf-complete-login button missing")
            let markerURL = URL(fileURLWithPath: "/tmp/fennec-ios-perf/login-ready.json")
            try? FileManager.default.removeItem(at: markerURL)
            let start = CFAbsoluteTimeGetCurrent()
            signInButton.tap()
            let ready = app.buttons["search-requests"].waitForExistence(timeout: 20)
            let elapsedMs = (CFAbsoluteTimeGetCurrent() - start) * 1000.0
            XCTAssertTrue(ready, "post-login transition did not reach home screen")
            // FEN-1093: the app times its own sign-in action to the second
            // display-link tick on the loaded home (PerfLoginReadyProbe).
            let marker = try readMarker(markerURL)
            let action = try XCTUnwrap(marker["login_action"] as? Double)
            let loginReady = try XCTUnwrap(marker["login_ready"] as? Double)
            let tapped = start + kCFAbsoluteTimeIntervalSince1970
            XCTAssertGreaterThan(action, tapped, "stale login marker")
            let duration = (loginReady - action) * 1000
            let tapToReady = (loginReady - tapped) * 1000
            XCTAssertGreaterThan(duration, 0)
            print("FEN-1093 post-login (\(Self.build)): action-to-ready=\(duration)ms tap-to-ready=\(tapToReady)ms XCTest-wall=\(elapsedMs)ms")
            if i > 0 {
                samples.append(duration)
                loginWallSamples.append(elapsedMs)
                loginTapToReadySamples.append(tapToReady)
            }
            app.terminate()
        }
        return samples
    }

    private func writeReport(metrics: [String: [Double]]) throws {
        let env = ProcessInfo.processInfo.environment
        let outPath = env["FENNEC_IOS_LAUNCH_PERF_OUT"] ?? Self.defaultOutputPath
        let outURL = URL(fileURLWithPath: outPath)
        try FileManager.default.createDirectory(at: outURL.deletingLastPathComponent(), withIntermediateDirectories: true)

        var encodedMetrics: [String: Any] = [:]
        for (name, values) in metrics {
            let sorted = values.sorted()
            let med = sorted[sorted.count / 2]
            let p95Idx = min(sorted.count - 1, max(0, Int(ceil(Double(sorted.count) * 0.95)) - 1))
            encodedMetrics[name] = [
                "values": values,
                "median": med,
                "p95": sorted[p95Idx],
                "worst": sorted.last ?? 0,
                "count": values.count,
            ]
        }

        let report: [String: Any] = [
            "kind": "ios_launch",
            "at": ISO8601DateFormatter().string(from: .now),
            "provenance": [
                "platform": "ios-simulator",
                "build": Self.build,
                "cache_contents": cacheContents,
                "cached_first": ProcessInfo.processInfo.environment["FENNEC_IOS_CACHED_FIRST"] == "1",
                "cached_boundary": "Separate untimed launch seeds the production Cached format from the fixture-backed store. Cached launch loads that file synchronously through WorkspaceStore.loadCache, with no fixture parsing or network refresh. load_cache measures Data(contentsOf:) plus JSONDecoder.decode on main; cold_start_cached ends at the loaded home second display-link tick. Process-cold, OS file cache is not evicted.",
                "measurement_boundary": "Build \(Self.build); Debug metrics carry a _debug suffix and are diagnostics only. Cold: XCUIApplication launch dispatch to two display-link ticks after loaded home search button (kernel process start checked); pre_app_init is kernel process start to FennecApp.init; legacy XCTest wall samples retained. Warm: XCUIApplication activate dispatch to two display-link ticks after active loaded home (stale markers rejected); legacy XCTest wall samples retained. Login: in-app sign-in action to two display-link ticks after loaded home (FEN-1093); tap_to_ready starts before XCTest tap(); legacy tap-to-search-button XCTest wall retained.",
            ],
            "metrics": encodedMetrics,
        ]

        let data = try JSONSerialization.data(withJSONObject: report, options: [.prettyPrinted, .sortedKeys])
        try data.write(to: outURL, options: .atomic)
    }
}
