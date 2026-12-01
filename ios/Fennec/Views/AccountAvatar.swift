import FennecCore
import SwiftUI
import UIKit

/// FEN-447: the signed-in account's picture in a circle. The Go core fetches
/// Runta's `avatar_url` once, crops and scales it to the pixels drawn, and
/// keeps the PNG in the app's caches; here it is decoded once per app run.
/// The initials (`fallback`) show when there is no picture, while it loads,
/// and if it fails.
struct AccountAvatar<Fallback: View>: View {
    let core: FennecmobileAuth
    let url: String?
    let size: CGFloat
    @ViewBuilder var fallback: () -> Fallback
    @Environment(\.displayScale) private var displayScale
    @State private var image: UIImage?

    private var pixels: Int { AvatarImages.pixels(size: size, scale: displayScale) }

    var body: some View {
        Group {
            if let image = AvatarImages.shown(url: url, pixels: pixels, loaded: image) {
                Image(uiImage: image)
                    .renderingMode(.original) // toolbars tint images otherwise
                    .resizable()
                    .interpolation(.high)
                    .frame(width: size, height: size)
                    .clipShape(Circle())
                    .accessibilityIdentifier("account-avatar-picture")
            } else {
                fallback()
            }
        }
        .task(id: "\(url ?? "")|\(pixels)") {
            image = AvatarImages.cached(url: url, pixels: pixels)
            guard image == nil, let url else { return }
            image = await AvatarImages.load(core: core, url: url, pixels: pixels)
        }
    }
}

/// The decoded pictures, by URL and size, for the app run.
@MainActor
enum AvatarImages {
    private static var images: [String: UIImage] = [:]

    static func pixels(size: CGFloat, scale: CGFloat) -> Int {
        min(512, max(16, Int((size * max(scale, 1)).rounded(.up))))
    }

    /// The picture to draw, or nil for the initials: no URL, not loaded
    /// yet, or loading failed.
    static func shown(url: String?, pixels: Int, loaded: UIImage?) -> UIImage? {
        guard let url else { return nil }
        return loaded ?? images[key(url, pixels)]
    }

    static func cached(url: String?, pixels: Int) -> UIImage? {
        url.flatMap { images[key($0, pixels)] }
    }

    static func load(core: FennecmobileAuth, url: String, pixels: Int) async -> UIImage? {
        let path = await Task.detached { try? goCall { core.avatar(url, pixels: pixels, error: $0) } }.value
        guard let path, !path.isEmpty,
              let image = await Task.detached(operation: { UIImage(contentsOfFile: path)?.preparingForDisplay() }).value
        else { return nil }
        images[key(url, pixels)] = image
        return image
    }

    private static func key(_ url: String, _ pixels: Int) -> String { "\(pixels)|\(url)" }
}
