import Foundation

let target = URL(fileURLWithPath: CommandLine.arguments[2], isDirectory: true)
let file = URL(fileURLWithPath: CommandLine.arguments[3])
if CommandLine.arguments[1] == "save" {
    try target.bookmarkData().write(to: file)
} else {
    var stale = false
    let resolved = try URL(resolvingBookmarkData: Data(contentsOf: file),
                           options: [.withoutUI, .withoutMounting], relativeTo: nil,
                           bookmarkDataIsStale: &stale)
    guard !stale && resolved.standardizedFileURL.path == target.standardizedFileURL.path else {
        fatalError("Original bookmark is stale or resolves to a different application")
    }
}
