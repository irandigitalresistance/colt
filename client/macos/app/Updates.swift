import AppKit
import SwiftUI

struct DesktopRelease: Decodable, Identifiable {
    let version: String
    let size: Int64
    var id: String { version }
    var fileSize: String { ByteCountFormatter.string(fromByteCount: size, countStyle: .file) }
    var notes: URL? { URL(string: "https://github.com/irandigitalresistance/colt/releases/tag/v\(version)") }

    func status(installed: String) -> String {
        switch version.compare(installed, options: .numeric) {
        case .orderedDescending: return "Update available"
        case .orderedSame: return "Installed version"
        case .orderedAscending: return "Older than your installed version"
        }
    }
}

private struct UpdateEvent: Decodable {
    let releases: [DesktopRelease]?
    let progress: Int?
    let filename: String?
    let error: String?
}

@MainActor
final class UpdateModel: ObservableObject {
    @Published private(set) var versions = [DesktopRelease]()
    @Published private(set) var busy = false
    @Published private(set) var progress: Int?
    @Published private(set) var error: String?
    @Published private(set) var saved: URL?
    @Published var selection = "" {
        didSet { saved = nil; error = nil }
    }

    var selected: DesktopRelease? { versions.first { $0.version == selection } }
    private var process: Process?
    private let helper: URL?
    private let folder: URL?

    init(helper: URL? = Bundle.main.url(forAuxiliaryExecutable: "colt-macos"),
         folder: URL? = FileManager.default.urls(for: .downloadsDirectory, in: .userDomainMask).first) {
        self.helper = helper
        self.folder = folder
    }

    func check() { run(["updates", "list"]) }

    func download() {
        guard let release = selected else { return }
        guard let folder else {
            error = "Could not locate your Downloads folder."
            return
        }
        run(["updates", "download", release.version, folder.path])
    }

    func cancel() {
        if let process, process.isRunning { process.terminate() }
        process = nil
        progress = nil
        busy = false
    }

    private func run(_ arguments: [String]) {
        guard !busy else { return }
        guard let helper else {
            error = "The COLT helper is missing. Reinstall the app."
            return
        }
        error = nil
        saved = nil
        progress = nil
        let child = Process()
        let pipe = Pipe()
        child.executableURL = helper
        child.arguments = arguments
        child.standardOutput = pipe
        child.standardError = FileHandle.nullDevice
        do {
            try child.run()
        } catch {
            self.error = "Could not start the COLT update checker."
            return
        }
        busy = true
        process = child
        Task {
            defer {
                if process === child {
                    busy = false
                    process = nil
                    progress = nil
                }
            }
            do {
                for try await line in pipe.fileHandleForReading.bytes.lines {
                    guard process === child else { return }
                    let event = try JSONDecoder().decode(UpdateEvent.self, from: Data(line.utf8))
                    if let message = event.error {
                        error = message
                        return
                    }
                    if let list = event.releases, let first = list.first {
                        versions = list
                        selection = first.version
                        return
                    }
                    if let filename = event.filename, let folder,
                       filename.hasSuffix(".zip"), !filename.contains("/") {
                        saved = folder.appendingPathComponent(filename)
                        return
                    }
                    if let percent = event.progress { progress = percent }
                }
            } catch {
                if child.isRunning { child.terminate() }
            }
            if process === child { error = "The update check stopped. Please retry." }
        }
    }
}

struct UpdateSheet: View {
    @Environment(\.dismiss) private var dismiss
    @StateObject private var model = UpdateModel()
    private let installed = Bundle.main.object(forInfoDictionaryKey: "CFBundleShortVersionString") as? String ?? ""

    var body: some View {
        VStack(alignment: .leading, spacing: 16) {
            HStack(spacing: 12) {
                Image(systemName: "arrow.down.circle.fill")
                    .font(.system(size: 32)).foregroundStyle(Color.accentColor)
                    .accessibilityHidden(true)
                VStack(alignment: .leading, spacing: 3) {
                    Text("COLT updates").font(.title2.bold())
                    Text("Installed \(installed) · macOS universal").foregroundStyle(.secondary)
                }
            }

            if let release = model.selected {
                VStack(alignment: .leading, spacing: 10) {
                    Picker("Version", selection: $model.selection) {
                        ForEach(model.versions) { item in
                            Text("\(item.version)\(item.id == model.versions.first?.id ? " · Latest" : "") · \(item.fileSize)")
                                .tag(item.id)
                        }
                    }
                    .disabled(model.busy)
                    HStack {
                        Text(release.status(installed: installed)).font(.callout)
                        Spacer()
                        if let url = release.notes { Link("Release notes ↗", destination: url) }
                    }
                }
                .padding(14)
                .background(.quaternary.opacity(0.5), in: RoundedRectangle(cornerRadius: 10))
            }
            if model.busy {
                if let percent = model.progress {
                    ProgressView(value: Double(percent), total: 100) {
                        Text(percent == 100 ? "Verifying ZIP…" : "Downloading \(percent)%")
                    }
                } else {
                    HStack {
                        ProgressView().controlSize(.small)
                        Text(model.selected == nil ? "Checking GitHub…" : "Preparing download…")
                    }
                }
            } else if let saved = model.saved {
                Label("Verified and saved to Downloads", systemImage: "checkmark.circle.fill")
                    .foregroundStyle(.green)
                Text(saved.lastPathComponent).textSelection(.enabled)
            } else if let error = model.error {
                Label(error, systemImage: "exclamationmark.triangle")
                    .fixedSize(horizontal: false, vertical: true)
            } else {
                Text("COLT checks the ZIP against GitHub’s SHA-256 checksum and saves it to Downloads. Your installed app stays in place.")
                    .foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
            }

            HStack {
                Button("Close") { model.cancel(); dismiss() }.keyboardShortcut(.cancelAction)
                Spacer()
                if model.busy {
                    Button("Cancel") { model.cancel() }
                } else if let saved = model.saved {
                    Button("Show in Finder") { NSWorkspace.shared.activateFileViewerSelecting([saved]) }
                        .keyboardShortcut(.defaultAction)
                } else if model.selected != nil {
                    Button(model.error == nil ? "Download" : "Retry download") { model.download() }
                        .keyboardShortcut(.defaultAction)
                } else {
                    Button("Check again") { model.check() }.keyboardShortcut(.defaultAction)
                }
            }
        }
        .padding(24)
        .frame(width: 440)
        .onAppear { model.check() }
        .onDisappear { model.cancel() }
    }
}
