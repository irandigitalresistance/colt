import AppKit
import SwiftUI

private struct ReportEvent: Decodable {
    let message: String?
    let files: [String]?
    let done: Bool?
}

@MainActor
final class DiagnosticsModel: ObservableObject {
    @Published var minutes = 5
    @Published var lookup = false
    @Published var ping = false
    @Published private(set) var busy = false
    @Published private(set) var started: Date?
    @Published private(set) var paths: [String] = []
    @Published private(set) var message = ""
    @Published private(set) var canStop = false
    private let helper: URL?
    private var child: Process?

    init(helper: URL? = Bundle.main.url(forAuxiliaryExecutable: "colt-macos")) {
        self.helper = helper
    }

    func load() { perform(["list"]) }
    func start() { perform(["run", String(minutes), lookup ? "yes" : "no", ping ? "yes" : "no"]) }
    func remove(_ path: String) {
        if paths.contains(path) { perform(["delete", path]) }
    }
    func stop() {
        guard canStop, let child, child.isRunning else { return }
        canStop = false
        child.terminate()
        message = "Saving completed checks…"
    }

    private func perform(_ args: [String]) {
        guard !busy, let helper else { return }
        let process = Process()
        let pipe = Pipe()
        process.executableURL = helper
        process.arguments = ["diagnostics"] + args
        process.standardOutput = pipe
        process.standardError = FileHandle.nullDevice
        do { try process.run() } catch {
            message = "The diagnostics helper could not start."
            return
        }
        busy = true
        child = process
        if args.first == "run" { started = Date() }
        Task {
            defer {
                busy = false
                canStop = false
                child = nil
                started = nil
            }
            do {
                for try await line in pipe.fileHandleForReading.bytes.lines {
                    let event = try JSONDecoder().decode(ReportEvent.self, from: Data(line.utf8))
                    message = event.message ?? ""
                    if event.done == true {
                        paths = event.files ?? []
                        return
                    }
                    if message.hasPrefix("Starting") { canStop = true }
                }
            } catch { process.terminate() }
            message = "Diagnostics ended unexpectedly. Check the saved reports."
        }
    }
}

struct DiagnosticsSheet: View {
    @Environment(\.dismiss) private var dismiss
    @StateObject private var model = DiagnosticsModel()
    @State private var removing: String?

    var body: some View {
        VStack(alignment: .leading, spacing: 15) {
            Label("Generate Diagnostics", systemImage: "waveform.path.ecg").font(.title2.bold())
            Text("Disconnect COLT first. Every method sends small test messages to your gateway. Keep this Mac awake. The ZIP includes timings, data sizes and network details. Share it only with someone you trust.")
                .fixedSize(horizontal: false, vertical: true).foregroundStyle(.secondary)
            Group {
                Picker("Duration", selection: $model.minutes) {
                    Text("5 minutes").tag(5)
                    Text("10 minutes").tag(10)
                }.pickerStyle(.segmented)
                Toggle("Identify ISP via ipwho.is (it sees your public IP)", isOn: $model.lookup)
                Toggle("Ping my gateway 3 times to estimate return hops", isOn: $model.ping)
            }.disabled(model.busy)
            if let started = model.started {
                ProgressView(timerInterval: started...started.addingTimeInterval(Double(model.minutes * 60)), countsDown: false)
            }
            HStack {
                if model.message.hasPrefix("Diagnostics generated") {
                    Image(systemName: "checkmark.circle.fill").foregroundStyle(.green)
                }
                Text(model.message).font(.callout).textSelection(.enabled)
                Spacer()
                if model.started != nil {
                    Button("Stop & save") { model.stop() }.disabled(!model.canStop)
                } else {
                    Button("Start stability test") { model.start() }.buttonStyle(.borderedProminent).disabled(model.busy)
                }
            }
            Divider()
            Text("Recent ZIPs").font(.headline)
            Text("Share reveals the file in Finder. COLT keeps the last three reports, up to 2 MB each.")
                .font(.callout).foregroundStyle(.secondary)
            ForEach(model.paths, id: \.self) { path in
                HStack {
                    let file = URL(fileURLWithPath: path)
                    Text(file.lastPathComponent).font(.caption.monospaced()).lineLimit(1).truncationMode(.middle).help(file.lastPathComponent)
                    Spacer()
                    Button("Share") { NSWorkspace.shared.activateFileViewerSelecting([file]) }
                    Button("Delete", role: .destructive) { removing = path }
                }.disabled(model.busy)
            }
            HStack {
                Spacer()
                Button("Close") { dismiss() }.keyboardShortcut(.cancelAction).disabled(model.busy)
            }
        }
        .padding(24).frame(width: 560)
        .onAppear { model.load() }
        .interactiveDismissDisabled(model.busy)
        .alert("Delete this diagnostics ZIP?", isPresented: Binding(get: { removing != nil }, set: { if !$0 { removing = nil } })) {
            Button("Cancel", role: .cancel) {}
            Button("Delete", role: .destructive) { if let path = removing { model.remove(path) } }
        } message: { Text("Copies you shared or saved elsewhere will remain.") }
    }
}
