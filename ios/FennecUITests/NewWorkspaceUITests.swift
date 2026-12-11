import XCTest

final class NewWorkspaceUITests: XCTestCase {
    override func setUp() { continueAfterFailure = false }

    private func verifyNewWorkspace(
        language: String,
        newWorkspaceMenuTitle: String,
        defaultAgentLabel: String,
        screenshotName: String
    ) {
        let app = XCUIApplication()
        app.launchArguments = ["-homeMode", "tasks", 
            "-PreviewSignedIn", "YES",
            "-PreviewReadyAgents", "codex,claude,kimi",
            "-RuntaEnvironment", "production",
            "-appLanguage", language,
        ]
        app.launch()

        XCTAssertTrue(app.buttons["workspace-menu"].waitForExistence(timeout: 10))
        app.buttons["workspace-menu"].tap()
        let newWorkspace = app.buttons[newWorkspaceMenuTitle]
        XCTAssertTrue(newWorkspace.waitForExistence(timeout: 5))
        newWorkspace.tap()

        let nameField = app.textFields["new-workspace-name"]
        XCTAssertTrue(nameField.waitForExistence(timeout: 5))
        XCTAssertFalse(app.staticTexts[defaultAgentLabel].exists)

        nameField.tap()
        nameField.typeText("Mobile")

        let createButton = app.buttons["create-workspace"]
        XCTAssertTrue(createButton.waitForExistence(timeout: 3))
        XCTAssertTrue(createButton.isEnabled)

        let screenshot = app.screenshot()
        let attachment = XCTAttachment(screenshot: screenshot)
        attachment.name = screenshotName
        attachment.lifetime = .keepAlways
        add(attachment)
        if let dir = ProcessInfo.processInfo.environment["SCREENSHOT_DIR"], !dir.isEmpty {
            let url = URL(fileURLWithPath: dir, isDirectory: true)
            try? FileManager.default.createDirectory(at: url, withIntermediateDirectories: true)
            try? screenshot.pngRepresentation.write(to: url.appendingPathComponent("\(screenshotName).png"))
        }

        createButton.tap()
        XCTAssertTrue(nameField.waitForNonExistence(timeout: 5))
        XCTAssertTrue(app.buttons["workspace-menu"].waitForExistence(timeout: 5))
    }

    func testNewWorkspaceEnglish() {
        verifyNewWorkspace(
            language: "en-US",
            newWorkspaceMenuTitle: "New workspace",
            defaultAgentLabel: "Default agent",
            screenshotName: "ios-new-workspace-en"
        )
    }

    func testNewWorkspaceChinese() {
        verifyNewWorkspace(
            language: "zh-CN",
            newWorkspaceMenuTitle: "新建工作区",
            defaultAgentLabel: "默认 Agent",
            screenshotName: "ios-new-workspace-zh"
        )
    }
}
