import XCTest

final class NewProjectUITests: XCTestCase {
    override func setUp() { continueAfterFailure = false }

    private func verifyNewProject(
        language: String,
        newProjectMenuTitle: String,
        settingsMenuTitle: String,
        defaultAgentLabel: String,
        screenshotName: String
    ) {
        let app = XCUIApplication()
        app.launchArguments = [
            "-PreviewSignedIn", "YES",
            "-PreviewReadyAgents", "codex,claude,kimi",
            "-RuntaEnvironment", "production",
            "-appLanguage", language,
        ]
        app.launch()

        XCTAssertTrue(app.buttons["project-menu"].waitForExistence(timeout: 10))
        app.buttons["project-menu"].tap()
        let newProject = app.buttons[newProjectMenuTitle]
        XCTAssertTrue(newProject.waitForExistence(timeout: 5))
        newProject.tap()

        let nameField = app.textFields["new-project-name"]
        XCTAssertTrue(nameField.waitForExistence(timeout: 5))
        XCTAssertFalse(app.staticTexts[defaultAgentLabel].exists)

        nameField.tap()
        nameField.typeText("Mobile")

        let createButton = app.buttons["create-project"]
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

        // Open project settings on the newly created project and confirm
        // Multiple agents includes the ready agents from /v1/agents.
        XCTAssertTrue(app.buttons["project-menu"].waitForExistence(timeout: 5))
        app.buttons["project-menu"].tap()
        let settings = app.buttons[settingsMenuTitle]
        XCTAssertTrue(settings.waitForExistence(timeout: 5))
        settings.tap()
        XCTAssertTrue(app.staticTexts["Codex"].waitForExistence(timeout: 5))
        XCTAssertTrue(app.staticTexts["Claude Code"].exists)
        XCTAssertTrue(app.staticTexts["Kimi Code"].exists)
    }

    func testNewProjectEnglish() {
        verifyNewProject(
            language: "en-US",
            newProjectMenuTitle: "New project",
            settingsMenuTitle: "Project settings",
            defaultAgentLabel: "Default agent",
            screenshotName: "ios-new-project-en"
        )
    }

    func testNewProjectChinese() {
        verifyNewProject(
            language: "zh-CN",
            newProjectMenuTitle: "新建项目",
            settingsMenuTitle: "项目设置",
            defaultAgentLabel: "默认 Agent",
            screenshotName: "ios-new-project-zh"
        )
    }
}
