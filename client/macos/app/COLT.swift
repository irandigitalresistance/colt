import AppKit
import SwiftUI
import UniformTypeIdentifiers

private struct ClientState: Decodable {
    let profile: Bool
    let engine: Bool
    let active: Bool
    let endpoint: String?

    static let initial = ClientState(profile: false, engine: false, active: false, endpoint: nil)
}

private struct BackendError: LocalizedError {
    let message: String
    var errorDescription: String? { message }
}

@MainActor
private final class ClientModel: ObservableObject {
    @Published var state = ClientState.initial
    @Published var busy = false
    @Published var checked = false
    @Published var feedback = ""
    @Published var report = ""

    func refresh() async {
        guard !busy else { return }
        do {
            let state = try await Self.snapshot()
            if !busy {
                self.state = state
                checked = true
            }
        } catch {
            if !checked { feedback = "Could not read the local VPN state." }
        }
    }

    func chooseProfile() {
        let picker = NSOpenPanel()
        picker.message = "Choose your .colt profile or private BALE grant. Importing the profile again clears the grant."
        picker.allowedContentTypes = [UTType(filenameExtension: "colt") ?? .data]
        picker.canChooseDirectories = false
        picker.allowsMultipleSelection = false
        if picker.runModal() == .OK, let url = picker.url {
            perform(["import", url.path], success: "Profile imported.")
        }
    }

    func toggleVPN() {
        if state.active {
            perform(["disconnect"], privileged: true, success: "VPN disconnected.")
        } else if let support = FileManager.default.urls(for: .applicationSupportDirectory, in: .userDomainMask).first {
            let profile = support.appendingPathComponent("COLT/VPN/COLT-Desktop.conf")
            perform(["connect", profile.path], privileged: true, success: "")
        }
    }

    func testAllMethods() {
        guard !busy, state.profile, !state.active else { return }
        busy = true
        feedback = "Testing every configured method…"
        report = ""
        Task {
            defer { busy = false }
            do {
                let result = try await Self.command(["test-all-methods"])
                report = String(decoding: result, as: UTF8.self).trimmingCharacters(in: .newlines)
                feedback = ""
            } catch {
                feedback = error.localizedDescription
            }
        }
    }

    private func perform(_ arguments: [String], privileged: Bool = false, success: String) {
        guard !busy else { return }
        busy = true
        feedback = ""
        report = ""
        Task {
            defer { busy = false }
            do {
                _ = try await Self.command(arguments, privileged: privileged)
                state = try await Self.snapshot()
                checked = true
                feedback = success
            } catch {
                feedback = error.localizedDescription
                if let observed = try? await Self.snapshot() { state = observed }
            }
        }
    }

    private nonisolated static func snapshot() async throws -> ClientState {
        let data = try await command(["status"])
        return try JSONDecoder().decode(ClientState.self, from: data)
    }

    private nonisolated static func command(_ arguments: [String], privileged: Bool = false) async throws -> Data {
        guard let helper = Bundle.main.url(forAuxiliaryExecutable: "colt-macos") else {
            throw BackendError(message: "The COLT helper is missing. Rebuild the app.")
        }
        let script = """
        on run argv
            set invocation to quoted form of item 1 of argv
            repeat with element in rest of argv
                set invocation to invocation & space & quoted form of (contents of element)
            end repeat
            return do shell script invocation with administrator privileges
        end run
        """
        return try await Task.detached {
            let task = Process()
            if privileged {
                task.executableURL = URL(fileURLWithPath: "/usr/bin/osascript")
                task.arguments = ["-e", script, "--", helper.path] + arguments
            } else {
                task.executableURL = helper
                task.arguments = arguments
            }
            let output = Pipe()
            let failure = Pipe()
            task.standardOutput = output
            task.standardError = failure
            try task.run()
            let data = output.fileHandleForReading.readDataToEndOfFile()
            let message = failure.fileHandleForReading.readDataToEndOfFile()
            task.waitUntilExit()
            guard task.terminationStatus == 0 else {
                let text = String(decoding: message, as: UTF8.self).trimmingCharacters(in: .whitespacesAndNewlines)
                if text.contains("(-128)") {
                    throw BackendError(message: "Administrator approval was canceled.")
                }
                if privileged {
                    throw BackendError(message: "Could not change the VPN. Check administrator approval and the imported profile.")
                }
                throw BackendError(message: text.isEmpty ? "The COLT operation could not finish." : text)
            }
            return data
        }.value
    }
}

@main
struct COLTApplication: App {
    @StateObject private var model = ClientModel()
    @State private var showingUpdates = false
    @State private var showingDiagnostics = false

    var body: some Scene {
        WindowGroup("COLT") {
            VStack(alignment: .leading, spacing: 22) {
                HStack(spacing: 13) {
                    Image(systemName: "lock.shield.fill")
                        .font(.system(size: 30))
                        .foregroundStyle(Color.accentColor)
                        .accessibilityHidden(true)
                    VStack(alignment: .leading, spacing: 3) {
                        HStack {
                            Text("COLT").font(.largeTitle.bold())
                            Spacer()
                            Button("Generate Diagnostics") { showingDiagnostics = true }
                                .disabled(model.busy)
                            Button("Check for updates") { showingUpdates = true }
                                .help("Check GitHub for COLT releases")
                        }
                        Text("Device VPN · Automatic fallback with multi-method profiles").foregroundStyle(.secondary)
                    }
                }
                VStack(alignment: .leading, spacing: 10) {
                    HStack(spacing: 9) {
                        Circle()
                            .fill(model.state.active ? Color.green : Color.secondary.opacity(0.55))
                            .frame(width: 8, height: 8)
                            .accessibilityHidden(true)
                        Text(model.state.active ? "Tunnel active" : "Disconnected").font(.headline)
                    }
                    if let endpoint = model.state.endpoint {
                        Text(endpoint).textSelection(.enabled).foregroundStyle(.secondary)
                    } else {
                        Text("Import a .colt profile from your gateway.").foregroundStyle(.secondary)
                    }
                }
                .padding(16)
                .frame(maxWidth: .infinity, alignment: .leading)
                .background(.quaternary.opacity(0.5), in: RoundedRectangle(cornerRadius: 12))

                HStack {
                    Button("Import profile…") { model.chooseProfile() }
                        .disabled(model.busy || model.state.active)
                    Button("Test All Methods") { model.testAllMethods() }
                        .disabled(model.busy || !model.state.profile || model.state.active)
                    Spacer()
                    if model.busy { ProgressView().controlSize(.small) }
                    Button(model.state.active ? "Disconnect VPN" : "Connect VPN") { model.toggleVPN() }
                        .buttonStyle(.borderedProminent)
                        .disabled(model.busy || !model.state.active && (!model.state.profile || !model.state.engine))
                }

                if model.state.active {
                    Text("Disconnect COLT to test a fresh handshake.").foregroundStyle(.secondary)
                }
                if !model.report.isEmpty {
                    VStack(alignment: .leading, spacing: 10) {
                        HStack {
                            Text("Method results").font(.headline)
                            Spacer()
                            Button("Copy results") {
                                NSPasteboard.general.clearContents()
                                NSPasteboard.general.setString(model.report, forType: .string)
                            }
                        }
                        ScrollView {
                            Text(model.report).textSelection(.enabled)
                                .frame(maxWidth: .infinity, alignment: .leading)
                        }
                        .frame(height: 180)
                    }
                }

                if model.checked && model.state.profile && !model.state.engine {
                    Text("Install WireGuard tools with Homebrew").foregroundStyle(.secondary)
                    Text("brew install wireguard-tools").font(.system(.body, design: .monospaced))
                        .textSelection(.enabled)
                }
                if !model.feedback.isEmpty {
                    Text(model.feedback).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
                }
            }
            .padding(26)
            .frame(width: 520)
            .sheet(isPresented: $showingDiagnostics) { DiagnosticsSheet() }
            .sheet(isPresented: $showingUpdates) {
                UpdateSheet()
            }
            .task {
                while !Task.isCancelled {
                    await model.refresh()
                    try? await Task.sleep(for: .seconds(2))
                }
            }
        }
        .windowResizability(.contentSize)
        .commands {
            CommandGroup(after: .appInfo) {
                Button("Check for updates…") { showingUpdates = true }
                    .disabled(showingUpdates)
            }
        }
    }
}
