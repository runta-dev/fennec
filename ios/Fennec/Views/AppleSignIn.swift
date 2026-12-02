import AuthenticationServices
import UIKit

@MainActor
final class AppleSignIn: NSObject, ASAuthorizationControllerDelegate, ASAuthorizationControllerPresentationContextProviding {
    private var controller: ASAuthorizationController?
    private var completion: ((Result<ASAuthorization, Error>) -> Void)?

    func start(auth: RuntaAuth) {
        guard controller == nil, !auth.isAuthorizing else { return }
        let request = ASAuthorizationAppleIDProvider().createRequest()
        let epoch = auth.prepareApple(request)
        guard epoch > 0 else { return }
        let controller = ASAuthorizationController(authorizationRequests: [request])
        controller.delegate = self
        controller.presentationContextProvider = self
        self.controller = controller
        completion = { [weak auth] result in auth?.completeApple(result, epoch: epoch) }
        controller.performRequests()
    }

    func finish() {
        let previous = controller
        controller = nil
        completion = nil
        previous?.cancel()
    }

    private func complete(_ controller: ASAuthorizationController, result: Result<ASAuthorization, Error>) {
        guard self.controller === controller else { return }
        let completion = self.completion
        self.controller = nil
        self.completion = nil
        completion?(result)
    }

    nonisolated func authorizationController(controller: ASAuthorizationController, didCompleteWithAuthorization authorization: ASAuthorization) {
        MainActor.assumeIsolated { complete(controller, result: .success(authorization)) }
    }

    nonisolated func authorizationController(controller: ASAuthorizationController, didCompleteWithError error: Error) {
        MainActor.assumeIsolated { complete(controller, result: .failure(error)) }
    }

    nonisolated func presentationAnchor(for controller: ASAuthorizationController) -> ASPresentationAnchor {
        MainActor.assumeIsolated {
            UIApplication.shared.connectedScenes
                .compactMap { $0 as? UIWindowScene }
                .flatMap(\.windows)
                .first { $0.isKeyWindow } ?? ASPresentationAnchor()
        }
    }
}
