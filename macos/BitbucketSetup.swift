// Bitbucket Setup: enter the Bitbucket URL and an HTTP access token, check them, save them; add the
// bitbucket-cli plugin to Claude Code. All logic is in the bbs CLI (`check --json`, then `login`)
// and the claude CLI (`plugin ... --json`); this only shows the result.
import SwiftUI

let bbs = "/usr/local/bin/bbs"
/// The plugin's directory marketplace, installed by the .pkg (scripts/package-macos.sh).
let pluginMarketplaceDir = "/usr/local/share/bitbucket-cli/claude-plugin"
/// Build settings stamped into Info.plist by scripts/package-macos.sh (PLUGIN_MARKETPLACE, BITBUCKET_SERVER_URL).
func plistString(_ key: String) -> String {
    (Bundle.main.object(forInfoDictionaryKey: key) as? String)?
        .trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
}
let pluginID: String = { let v = plistString("BitbucketPluginID"); return v.isEmpty ? "bitbucket-cli@bitbucket-cli-marketplace" : v }()
/// The build's default server, possibly empty. The saved login's URL wins over it (see Setup.task).
let defaultServer = plistString("BitbucketDefaultServerURL")
let serverPlaceholder = "https://bitbucket.example.com"

@main struct BitbucketSetup: App {
    @NSApplicationDelegateAdaptor(QuitOnClose.self) var delegate
    init() { signal(SIGPIPE, SIG_IGN) } // a child that exits early must not kill the app
    var body: some Scene {
        // Tall enough for the signed-in and plugin sections without scrolling; resizable
        // beyond that minimum.
        Window("Bitbucket Setup", id: "setup") { Setup().frame(minWidth: 600, minHeight: 760) }
            .defaultSize(width: 600, height: 760)
            .windowResizability(.contentMinSize).windowStyle(.hiddenTitleBar)
    }
}

class QuitOnClose: NSObject, NSApplicationDelegate {
    func applicationShouldTerminateAfterLastWindowClosed(_: NSApplication) -> Bool { true }
}

/// The output of `bbs check --json`.
struct Check: Decodable {
    let url, user, name, version, tokenSource: String
}

struct Setup: View {
    @State private var url = defaultServer
    @State private var token = ""
    @State private var check: Check?
    @State private var message: (ok: Bool, text: String)?
    @State private var busy = false

    var body: some View {
        Form {
            Section {
                HStack(spacing: 14) {
                    Image(systemName: "key.horizontal.fill")
                        .font(.system(size: 26, weight: .semibold)).foregroundStyle(.white)
                        .frame(width: 52, height: 52)
                        .background(.blue.gradient, in: .rect(cornerRadius: 12))
                    VStack(alignment: .leading, spacing: 2) {
                        Text("Bitbucket Setup").font(.title2.bold())
                        Text("Connects the bbs command to Bitbucket").foregroundStyle(.secondary)
                    }
                }.padding(.vertical, 4)
            }
            Section {
                TextField("Bitbucket URL", text: $url, prompt: Text(serverPlaceholder)).onSubmit(doCheck)
                SecureField("HTTP access token", text: $token, prompt: Text("Paste your token")).onSubmit(doCheck)
                Text("Create the token in Bitbucket: profile picture, Manage account, HTTP access tokens, Create token. Read permission is the minimum; add repository write to let bbs act on pull requests.")
                    .font(.caption).foregroundStyle(.secondary)
                HStack {
                    Spacer()
                    if busy { ProgressView().controlSize(.small) }
                    Button("Check", action: doCheck).disabled(busy || token.isEmpty || !urlOK)
                    Button("Save", action: save)
                        .buttonStyle(.borderedProminent).keyboardShortcut(.defaultAction)
                        .disabled(busy || token.isEmpty || !urlOK)
                }
                if !cleanURL.isEmpty && !urlOK {
                    Text("The URL must start with https://").font(.caption).foregroundStyle(.red)
                }
            } footer: {
                if let m = message {
                    Label(m.text, systemImage: m.ok ? "checkmark.seal.fill" : "exclamationmark.triangle.fill")
                        .foregroundStyle(m.ok ? .green : .red).textSelection(.enabled)
                }
            }
            if let c = check {
                Section("Signed in") {
                    LabeledContent(c.name, value: c.user)
                    LabeledContent("Server", value: "\(c.url), Bitbucket \(c.version)")
                    LabeledContent("Token from", value: c.tokenSource)
                }
            }
            ClaudePlugin()
        }
        .formStyle(.grouped)
        .animation(.default, value: check?.user)
        .task { // show the saved login's status, if any, and the URL it uses
            if let c = try? await runCheck([]) { check = c; url = c.url }
        }
    }

    var cleanURL: String { url.trimmingCharacters(in: .whitespacesAndNewlines) }
    /// Only an https URL with a host is sent to bbs.
    var urlOK: Bool {
        guard let u = URLComponents(string: cleanURL) else { return false }
        return u.scheme?.lowercased() == "https" && !(u.host ?? "").isEmpty
    }
    var cleanToken: String { token.trimmingCharacters(in: .whitespacesAndNewlines) }

    /// Verifies the typed token without saving it.
    func doCheck() {
        guard !cleanToken.isEmpty, urlOK else { return }
        busy = true
        Task {
            defer { busy = false }
            do {
                check = try await runCheck(["--url", cleanURL, "--token-stdin"], cleanToken)
                message = (true, "The token works. Click Save to keep it.")
            } catch {
                check = nil
                message = (false, "\(error)")
            }
        }
    }

    /// Checks a new token before saving it, so a typo never replaces a working one.
    func save() {
        guard !cleanToken.isEmpty, urlOK else { return }
        busy = true
        Task {
            defer { busy = false }
            do {
                check = try await runCheck(["--url", cleanURL, "--token-stdin"], cleanToken)
                let r = await run(bbs, ["login", "--url", cleanURL, "--token-stdin"], cleanToken)
                guard r.ok else { throw Failure(r.err) }
                token = ""
                let warnings = r.err.split(separator: "\n").filter { $0.hasPrefix("warning:") }.joined(separator: "\n")
                check = try await runCheck([]) // show the saved state
                let where_ = check?.tokenSource.hasPrefix("keychain") == true ? "your Keychain" : (check?.tokenSource ?? "the config file")
                message = (true, "Token saved in \(where_)." + (warnings.isEmpty ? "" : "\n" + warnings))
            } catch {
                check = nil
                message = (false, "\(error)")
            }
        }
    }
}

struct Failure: Error, CustomStringConvertible {
    let description: String
    init(_ stderr: String) {
        description = stderr.trimmingCharacters(in: .whitespacesAndNewlines)
            .replacingOccurrences(of: "error: ", with: "")
    }
}

func runCheck(_ args: [String], _ input: String = "") async throws -> Check {
    let r = await run(bbs, ["check", "--json"] + args, input)
    guard r.ok else { throw Failure(r.err) }
    return try JSONDecoder().decode(Check.self, from: Data(r.out.utf8))
}

/// The Claude Code section: installs or updates the bitbucket-cli plugin for this user.
/// Plugins are user settings in ~/.claude, shared by the claude CLI and the Code tab
/// of the Claude desktop app, so one install serves both.
struct ClaudePlugin: View {
    enum Status { case looking, noClaude, noPayload, ready(claude: String, installed: String?) }
    @State private var state = Status.looking
    @State private var message: (ok: Bool, text: String)?
    @State private var busy = false
    let bundled = bundledPluginVersion()
    let skillCopy = NSHomeDirectory() + "/.claude/skills/bitbucket-cli"

    var body: some View {
        Section {
            HStack {
                VStack(alignment: .leading, spacing: 2) {
                    Text("bitbucket-cli plugin")
                    Text(status).font(.caption).foregroundStyle(.secondary)
                }
                Spacer()
                if busy { ProgressView().controlSize(.small) }
                if case let .ready(claude, installed) = state, installed != bundled {
                    Button(installed == nil ? "Install" : "Update") { install(claude, update: installed != nil) }
                        .disabled(busy)
                }
            }
        } header: {
            Text("Claude Code")
        } footer: {
            VStack(alignment: .leading, spacing: 4) {
                if let m = message {
                    Label(m.text, systemImage: m.ok ? "checkmark.seal.fill" : "exclamationmark.triangle.fill")
                        .foregroundStyle(m.ok ? .green : .red).textSelection(.enabled)
                }
                if case .ready = state, FileManager.default.fileExists(atPath: skillCopy) {
                    Text("\(skillCopy) also exists, so Claude would load the bitbucket-cli skill twice. Remove that copy once the plugin is installed.")
                }
            }
        }
        .task { await refresh() }
    }

    var status: String {
        switch state {
        case .looking: "Looking for Claude Code…"
        case .noClaude: "Claude Code not found. Install it (or the Claude desktop app), then reopen Bitbucket Setup."
        case .noPayload: "Not part of this installation: \(pluginMarketplaceDir) is missing."
        case let .ready(_, installed?) where installed == bundled: "Installed (\(installed)). Teaches Claude the bbs commands."
        case let .ready(_, installed?): "Version \(installed) installed, \(bundled ?? "?") available."
        case .ready: "Teaches Claude the bbs commands, in the terminal and in the Claude app's Code tab."
        }
    }

    func refresh() async {
        guard bundled != nil else { state = .noPayload; return }
        guard let claude = await findClaude() else { state = .noClaude; return }
        let r = await run(claude, ["plugin", "list", "--json"], env: claudeEnv(claude))
        struct Installed: Decodable { let id: String; let version: String? }
        let list = (try? JSONDecoder().decode([Installed].self, from: Data(r.out.utf8))) ?? []
        state = .ready(claude: claude, installed: list.first { $0.id == pluginID }.map { $0.version ?? "?" })
    }

    func install(_ claude: String, update: Bool) {
        busy = true
        Task {
            defer { busy = false }
            do {
                // Both are idempotent: add reports a known marketplace as ok, update an up-to-date plugin.
                try await step(claude, ["plugin", "marketplace", "add", pluginMarketplaceDir, "--json"])
                try await step(claude, ["plugin", update ? "update" : "install", pluginID, "--scope", "user", "--json"])
                message = (true, "Done. Start a new Claude Code session (in the terminal or the Claude app) to load it.")
            } catch {
                message = (false, "\(error)")
            }
            await refresh()
        }
    }

    /// Runs one `claude plugin ... --json` command; its last stdout line is {"outcome", "message"}.
    func step(_ claude: String, _ args: [String]) async throws {
        let r = await run(claude, args, env: claudeEnv(claude))
        struct Result: Decodable { let outcome: String; let message: String? }
        let last = r.out.split(separator: "\n").last.map(String.init) ?? ""
        let res = try? JSONDecoder().decode(Result.self, from: Data(last.utf8))
        guard r.ok, res?.outcome == "ok" else { throw Failure(res?.message ?? (r.err.isEmpty ? r.out : r.err)) }
    }
}

/// The plugin version shipped in this .pkg, from its marketplace manifest.
func bundledPluginVersion() -> String? {
    struct Manifest: Decodable { struct Plugin: Decodable { let name: String; let version: String? }; let plugins: [Plugin] }
    let url = URL(fileURLWithPath: pluginMarketplaceDir).appending(path: ".claude-plugin/marketplace.json")
    guard let data = try? Data(contentsOf: url), let m = try? JSONDecoder().decode(Manifest.self, from: data) else { return nil }
    return m.plugins.first { $0.name == "bitbucket-cli" }?.version
}

/// The claude CLI: the usual install locations, then the copy bundled with the Claude
/// desktop app (newest version), then the interactive login shell's PATH (nvm and the
/// like). An app gets launchd's bare PATH, so `claude` alone wouldn't be found.
func findClaude() async -> String? {
    let fm = FileManager.default, home = NSHomeDirectory()
    let known = ["\(home)/.local/bin/claude", "\(home)/.claude/local/claude", "/opt/homebrew/bin/claude", "/usr/local/bin/claude"]
    if let c = known.first(where: { fm.isExecutableFile(atPath: $0) }) { return c }
    // ~/Library/Application Support/Claude/claude-code/<version>/<hash>/claude.app/Contents/MacOS/claude
    let root = "\(home)/Library/Application Support/Claude/claude-code"
    let versions = ((try? fm.contentsOfDirectory(atPath: root)) ?? [])
        .sorted { $0.compare($1, options: .numeric) == .orderedDescending }
    for v in versions {
        for h in (try? fm.contentsOfDirectory(atPath: "\(root)/\(v)")) ?? [] {
            let c = "\(root)/\(v)/\(h)/claude.app/Contents/MacOS/claude"
            if fm.isExecutableFile(atPath: c) { return c }
        }
    }
    return await shellLookup("claude")
}

/// `command -v NAME` in the user's interactive login shell. The answer goes through a
/// temp file, not a pipe: a background process started by the shell's rc files would
/// keep a pipe open, and reading it would never end. Gives up after 10 seconds.
func shellLookup(_ name: String) async -> String? {
    await Task.detached {
        let tmp = FileManager.default.temporaryDirectory.appending(path: "bitbucket-setup-\(UUID().uuidString)")
        defer { try? FileManager.default.removeItem(at: tmp) }
        let p = Process()
        p.executableURL = URL(fileURLWithPath: ProcessInfo.processInfo.environment["SHELL"] ?? "/bin/zsh")
        p.arguments = ["-ilc", "command -v \"$0\" >\"$1\"", name, tmp.path(percentEncoded: false)]
        p.standardInput = FileHandle.nullDevice
        p.standardOutput = FileHandle.nullDevice
        p.standardError = FileHandle.nullDevice
        guard (try? p.run()) != nil else { return nil }
        let deadline = Date.now.addingTimeInterval(10)
        while p.isRunning && Date.now < deadline { try? await Task.sleep(for: .milliseconds(100)) }
        if p.isRunning { p.terminate(); return nil }
        let out = (try? String(contentsOf: tmp, encoding: .utf8)) ?? ""
        let c = out.trimmingCharacters(in: .whitespacesAndNewlines)
        return c.hasPrefix("/") && FileManager.default.isExecutableFile(atPath: c) ? c : nil
    }.value
}

/// claude's directory first on PATH: an npm install is a `#!/usr/bin/env node` script.
func claudeEnv(_ claude: String) -> [String: String] {
    var env = ProcessInfo.processInfo.environment
    let dir = URL(fileURLWithPath: claude).resolvingSymlinksInPath().deletingLastPathComponent().path(percentEncoded: false)
    env["PATH"] = [dir, "/opt/homebrew/bin", "/usr/local/bin", env["PATH"] ?? "/usr/bin:/bin:/usr/sbin:/sbin"].joined(separator: ":")
    return env
}

/// Runs a program off the main thread with input on stdin (the token never goes into argv).
func run(_ exe: String, _ args: [String], _ input: String = "", env: [String: String]? = nil)
    async -> (ok: Bool, out: String, err: String) {
    await Task.detached {
        let p = Process(), inp = Pipe(), out = Pipe(), err = Pipe()
        p.executableURL = URL(fileURLWithPath: exe)
        p.arguments = args
        if let env { p.environment = env }
        (p.standardInput, p.standardOutput, p.standardError) = (inp, out, err)
        do { try p.run() } catch { return (false, "", "Can't run \(exe): \(error.localizedDescription)") }
        try? inp.fileHandleForWriting.write(contentsOf: Data(input.utf8)) // the child may exit without reading
        try? inp.fileHandleForWriting.close()
        let o = out.fileHandleForReading.readDataToEndOfFile() // both outputs are small,
        let e = err.fileHandleForReading.readDataToEndOfFile() // so reading in turn can't block
        p.waitUntilExit()
        return (p.terminationStatus == 0, String(decoding: o, as: UTF8.self), String(decoding: e, as: UTF8.self))
    }.value
}
