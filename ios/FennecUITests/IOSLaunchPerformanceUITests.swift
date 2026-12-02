import XCTest

/// Out-of-process iOS Simulator launch and sign-in transition benchmarks (FEN-649).
/// Measures real cold start, warm start (background -> foreground), and post-login
/// first screen latency against a real-account-scale fixture.
///
/// Outputs JSON to FENNEC_IOS_LAUNCH_PERF_OUT
/// (default: /tmp/fennec-ios-perf/launch-bench.json).
final class IOSLaunchPerformanceUITests: XCTestCase {
    private static let defaultFixturePath = "/tmp/fennec-ios-perf/fixture.json"
    private static let defaultOutputPath = "/tmp/fennec-ios-perf/launch-bench.json"

    override func setUp() {
        continueAfterFailure = false
    }

    func testLaunchAndLoginBenchmarks() throws {
        let iterations = 5
        var metrics: [String: [Double]] = [:]

        metrics["ios.cold_start_ms"] = try measureColdStart(iterations: iterations)
        metrics["ios.warm_start_ms"] = try measureWarmStart(iterations: iterations)
        metrics["ios.post_login_first_screen_ms"] = try measurePostLoginFirstScreen(iterations: iterations)

        try writeReport(metrics: metrics)
    }

    private func baseLaunchArguments(signedOut: Bool) -> [String] {
        var args = ["-PerfRealisticScale", "YES", "-appLanguage", "en-US"]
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

    private func measureColdStart(iterations: Int) throws -> [Double] {
        var samples: [Double] = []
        // 1 warmup launch to warm Simulator dyld cache
        for i in 0..<(iterations + 1) {
            let app = XCUIApplication()
            app.terminate()
            app.launchArguments = baseLaunchArguments(signedOut: false)
            let start = CFAbsoluteTimeGetCurrent()
            app.launch()
            let ready = app.buttons["search-requests"].waitForExistence(timeout: 20)
            let elapsedMs = (CFAbsoluteTimeGetCurrent() - start) * 1000.0
            XCTAssertTrue(ready, "cold start did not reach interactive home screen")
            if i > 0 { samples.append(elapsedMs) }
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
        for i in 0..<(iterations + 1) {
            XCUIDevice.shared.press(.home)
            // Wait briefly until app is backgrounded
            _ = app.wait(for: .runningBackground, timeout: 5)
            let start = CFAbsoluteTimeGetCurrent()
            app.activate()
            let active = app.wait(for: .runningForeground, timeout: 10)
            let ready = app.buttons["search-requests"].waitForExistence(timeout: 10)
            let elapsedMs = (CFAbsoluteTimeGetCurrent() - start) * 1000.0
            XCTAssertTrue(active && ready, "warm start did not return to interactive home screen")
            if i > 0 { samples.append(elapsedMs) }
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
            let start = CFAbsoluteTimeGetCurrent()
            signInButton.tap()
            let ready = app.buttons["search-requests"].waitForExistence(timeout: 20)
            let elapsedMs = (CFAbsoluteTimeGetCurrent() - start) * 1000.0
            XCTAssertTrue(ready, "post-login transition did not reach home screen")
            if i > 0 { samples.append(elapsedMs) }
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
                "measurement_boundary": "XCUIApplication launch/activate/login tap to interactive home screen (search-requests button visible)",
            ],
            "metrics": encodedMetrics,
        ]

        let data = try JSONSerialization.data(withJSONObject: report, options: [.prettyPrinted, .sortedKeys])
        try data.write(to: outURL, options: .atomic)
    }
}
