import SwiftUI

/// The settings window: what belongs to the app, and what belongs to each repository's daemon.
///
/// The two are kept apart because they are not the same kind of thing. Appearance is a preference
/// of this Mac and lives in its defaults; the loop's config is read by a daemon and by every agent
/// it launches, and changing it changes what the loop spends money on.
struct PreferencesView: View {
    @Environment(Fleet.self) private var fleet

    var body: some View {
        TabView {
            AppPreferences()
                .tabItem { Label("General", systemImage: "gearshape") }
            ProjectSettings()
                .environment(fleet)
                .tabItem { Label("Projects", systemImage: "cube") }
        }
        .frame(width: 640, height: 620)
    }
}

/// The app's own settings, and the two version numbers. Nothing here reaches a daemon.
struct AppPreferences: View {
    @Environment(Fleet.self) private var fleet
    @AppStorage(Preference.shapeOnly) private var shapeOnly = false
    @AppStorage(Preference.notifyOnAttention) private var notify = true
    @AppStorage(Preference.compactRows) private var compact = false

    var body: some View {
        Form {
            Section {
                Picker("Status marks", selection: $shapeOnly) {
                    Text("Colour and shape").tag(false)
                    Text("Shape only").tag(true)
                }
                .pickerStyle(.inline)
                Toggle("Notify me when an agent waits", isOn: $notify)
                Toggle("Compact rows", isOn: $compact)
            } header: {
                Text("Appearance")
            } footer: {
                Text("An agent waiting for you is the only notification telar sends.")
                    .font(Typography.meta)
            }

            ProviderKeys()

            Section {
                LabeledContent("This app", value: AppBuild.version)
                // Per repository and not once for the app: there is one daemon per repository and
                // nothing keeps them on the same build.
                ForEach(fleet.repos) { repo in
                    if let board = repo.board {
                        LabeledContent(repo.name, value: repo.isCached && !repo.isRunning
                                       ? "\(board.version) · when it last answered"
                                       : board.version)
                    }
                }
            } header: {
                Text("Version")
            } footer: {
                Text("The engine is a separate program, one daemon per repository, and nothing "
                     + "updates them together. When a board is missing something this app expects, "
                     + "these numbers are where it shows.")
                    .font(Typography.meta)
            }
        }
        .formStyle(.grouped)
    }
}

/// The key a `[[provider]]` needs, for every repository at once.
///
/// It sits in General and not in Projects because it is not part of any repository's config: the
/// config names the variable, the keychain holds the value, and one key serves every daemon on
/// this Mac. A key per project would be a second place to rotate it from.
///
/// The stored key is never read back into the field. It is shown as "saved" or not, which is the
/// only question a settings window can answer honestly about a secret — and typing over it is the
/// same gesture as changing it.
private struct ProviderKeys: View {
    /// The account the engine looks under is the environment variable's name, so this string is the
    /// contract with `key_env` in the config. Changing it here changes it in the provider too.
    private static let account = "DEEPSEEK_API_KEY"

    @State private var typed = ""
    @State private var stored = Keychain.read(account: account) != nil
    @State private var fault: String?

    var body: some View {
        Section {
            SecureField("DeepSeek API key", text: $typed, prompt: Text(stored ? "Saved" : "Not set"))
                .textContentType(.password)
                .onSubmit(save)
            HStack {
                Button("Save", action: save)
                    .disabled(typed.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
                if stored {
                    Button("Remove", role: .destructive, action: remove)
                }
            }
            if let fault {
                Text(fault)
                    .font(Typography.meta)
                    .foregroundStyle(.red)
            }
        } header: {
            Text("Provider keys")
        } footer: {
            Text("Stored in this Mac's keychain, encrypted, once for every repository. A daemon "
                 + "reads it when it launches a turn on a model a `[[provider]]` claims — the first "
                 + "time one does, macOS asks whether to let it, and Always Allow is what stops it "
                 + "asking again. A key exported in the shell wins over this one.")
                .font(Typography.meta)
        }
    }

    private func save() {
        do {
            try Keychain.save(typed, account: Self.account)
            typed = ""
            stored = Keychain.read(account: Self.account) != nil
            fault = nil
        } catch {
            fault = error.localizedDescription
        }
    }

    private func remove() {
        do {
            try Keychain.delete(account: Self.account)
            typed = ""
            stored = false
            fault = nil
        } catch {
            fault = error.localizedDescription
        }
    }
}

/// One repository's block of the machine's config, editable.
///
/// The draft is local and the save is explicit. Writing on every keystroke would mean a file on
/// disk —and a daemon adopting it— for every character of a half-typed branch name; and the engine
/// refuses a config it cannot run, so a field mid-edit would spend the whole window arguing.
///
/// What IS live is the other direction: the daemon pushes a `config` event whenever the file
/// changes, whoever changed it, and a draft nobody has touched follows along. One that has been
/// touched does not — that would take away what somebody is in the middle of typing — and the
/// window says so instead.
struct ProjectSettings: View {
    @Environment(Fleet.self) private var fleet
    @Environment(\.colorScheme) private var scheme

    @State private var chosen: RepoModel.ID?
    @State private var draft: Configuration?
    /// The config the draft was taken from. Dirty is measured against this and not against the
    /// board's current one: otherwise a file edited elsewhere makes an untouched draft look edited.
    @State private var taken: Configuration?
    @State private var page = Page.loop

    private enum Page: String, CaseIterable, Hashable {
        case loop = "Loop", roles = "Roles", complexity = "Complexity", providers = "Providers"
    }

    private var repo: RepoModel? { fleet.repo(chosen ?? fleet.selection) }

    var body: some View {
        VStack(spacing: 0) {
            chooser
            Divider()
            if let repo, let binding = draftBinding {
                content(repo, binding)
                Divider()
                footer(repo)
            } else {
                unavailable
            }
        }
        .onAppear { adopt(repo) }
        .onChange(of: chosen) { adopt(repo) }
        // The file changed under the window. An untouched draft follows it; an edited one is left
        // alone and the footer says the two have diverged.
        .onChange(of: repo?.settings) {
            guard !isDirty else { return }
            adopt(repo)
        }
    }

    private var chooser: some View {
        HStack(spacing: 12) {
            Picker("Repository", selection: Binding(
                get: { chosen ?? fleet.selection },
                set: { chosen = $0 })) {
                    ForEach(fleet.repos) { Text($0.name).tag(RepoModel.ID?.some($0.id)) }
                }
                .labelsHidden()
                .frame(maxWidth: 240)
            Spacer()
            Picker("Section", selection: $page) {
                ForEach(Page.allCases, id: \.self) { Text($0.rawValue).tag($0) }
            }
            .pickerStyle(.segmented)
            .labelsHidden()
            .disabled(draft == nil)
        }
        .padding(.horizontal, 16)
        .padding(.vertical, 10)
    }

    @ViewBuilder
    private func content(_ repo: RepoModel, _ config: Binding<Configuration>) -> some View {
        VStack(spacing: 0) {
            if let fault = repo.configFault {
                banner(fault, tone: .fail, title: "The config cannot be run",
                       detail: "The loop is still going by the config below — the last one that "
                             + "worked. Fix the file, or save from here to write over it.")
            } else if !repo.isRunning {
                banner("Its daemon is stopped, so nothing here can be saved: the file is written by "
                       + "the daemon, and there is nobody to ask.",
                       tone: .absent, title: "Not running", detail: nil)
            }
            ScrollView {
                switch page {
                case .loop: LoopSettings(config: config)
                case .roles: RoleSettings(config: config)
                case .complexity: ComplexitySettings(config: config)
                case .providers: ProviderSettings(config: config)
                }
            }
        }
    }

    private func banner(_ message: String, tone: StateTone, title: String, detail: String?) -> some View {
        HStack(alignment: .top, spacing: 8) {
            StateMark(tone: tone, size: 9).padding(.top, 3)
            VStack(alignment: .leading, spacing: 2) {
                Text(title).font(Typography.body)
                Text([message, detail].compactMap { $0 }.joined(separator: " "))
                    .font(Typography.meta)
                    .foregroundStyle(.primary.opacity(Typography.metaOpacity))
                    .fixedSize(horizontal: false, vertical: true)
            }
            Spacer()
        }
        .padding(.horizontal, 16)
        .padding(.vertical, 10)
        .background(tone.wash(scheme, increased: false, at: 0.10))
        .overlay(alignment: .bottom) { Hairline() }
    }

    private var unavailable: some View {
        VStack(spacing: 6) {
            Text(headline).font(Typography.title)
            Text(explanation)
                .font(Typography.meta)
                .foregroundStyle(.primary.opacity(Typography.metaOpacity))
                .multilineTextAlignment(.center)
                .frame(maxWidth: 380)
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
    }

    private var headline: String {
        fleet.repos.isEmpty ? "No repositories yet" : "This daemon does not report its config"
    }

    private var explanation: String {
        if fleet.repos.isEmpty {
            return "telar keeps one daemon per repository. Run `telar init && telar up` inside one."
        }
        return "It predates 0.11.0, or it has not answered yet. `telar restart` in the repository "
             + "picks up a build that can be configured from here."
    }

    private func footer(_ repo: RepoModel) -> some View {
        HStack(spacing: 10) {
            if let complaint = draft?.complaint {
                Image(systemName: "exclamationmark.triangle")
                    .font(.system(size: 11))
                    .foregroundStyle(StateTone.fail.color(scheme))
                Text(complaint).font(Typography.meta).lineLimit(2)
            } else if let fault = repo.lastFault {
                Image(systemName: "exclamationmark.triangle")
                    .font(.system(size: 11))
                    .foregroundStyle(StateTone.fail.color(scheme))
                Text(fault).font(Typography.meta).lineLimit(2)
            } else if isDirty && repo.settings != taken {
                // Somebody saved from elsewhere —an editor, another window— while these edits were
                // open. Saying so is the whole answer: whoever is typing decides which one wins.
                Text("The config changed while you were editing. Saving writes over it; reverting "
                     + "takes the file's version.")
                    .font(Typography.meta)
                    .foregroundStyle(StateTone.attention.color(scheme))
                    .lineLimit(2)
            } else if isDirty {
                Text("Unsaved. The loop is still going by the file.")
                    .font(Typography.meta)
                    .foregroundStyle(.primary.opacity(Typography.metaOpacity))
            } else if let word = repo.lastWord {
                Text(word).font(Typography.meta)
                    .foregroundStyle(.primary.opacity(Typography.metaOpacity))
                    .lineLimit(2)
            }
            Spacer(minLength: 8)
            Button("Revert") { adopt(repo) }
                .disabled(!isDirty)
            Button("Save") { save(repo) }
                .buttonStyle(.borderedProminent)
                .keyboardShortcut(.defaultAction)
                .disabled(!isDirty || draft?.complaint != nil || !repo.isRunning || repo.working)
        }
        .padding(.horizontal, 16)
        .padding(.vertical, 10)
    }

    private var isDirty: Bool { draft != nil && draft != taken }

    /// Not `Binding($draft)`: the body only reaches this once it has already established there is a
    /// draft, and unwrapping here keeps every field below writing into a plain `Configuration`.
    private var draftBinding: Binding<Configuration>? {
        guard draft != nil else { return nil }
        return Binding(get: { draft ?? taken ?? Configuration.empty },
                       set: { draft = $0 })
    }

    private func adopt(_ repo: RepoModel?) {
        draft = repo?.settings
        taken = repo?.settings
        repo?.lastFault = nil
    }

    private func save(_ repo: RepoModel) {
        guard let draft else { return }
        repo.save(draft)
        // Taken as saved right away, so the window stops calling itself dirty while the daemon
        // answers. If the daemon refuses, its sentence lands in `lastFault` and the draft is still
        // exactly what was typed — nothing was lost, and nothing was written either.
        taken = draft
    }
}

// MARK: - The three pages

/// What the loop does and how fast: the numbers that decide how much of your GitHub quota and how
/// many agents telar spends on a quiet afternoon.
/// The endpoints that are not Anthropic: the switch, and everything behind it.
///
/// A page of its own because it is the one part of the config that is not about this repository's
/// work — it is about where that work is sent — and because "add DeepSeek to this repo" has to be
/// something you can do here. It was a file-only block before, which meant a second repository
/// could only be set up by hand.
private struct ProviderSettings: View {
    @Binding var config: Configuration

    var body: some View {
        Form {
            ForEach($config.providers) { $provider in
                ProviderRow(provider: $provider) {
                    config.providers.removeAll { $0.prefix == provider.prefix }
                }
            }
            Section {
                Button {
                    config.providers.append(ProviderSetting())
                } label: {
                    Label("Add a provider", systemImage: "plus")
                }
                .buttonStyle(.borderless)
            } footer: {
                Text("A provider answers the same API as Anthropic, so telar still launches Claude "
                     + "Code and the hooks, the log and the usage report go on working. A new one "
                     + "arrives filled in for DeepSeek, which is the one this has been used against.")
                    .font(Typography.meta)
            }
        }
        .formStyle(.grouped)
    }
}

/// One provider. The switch first, because it is what anybody comes here to flip; the rest is
/// set-up you do once.
private struct ProviderRow: View {
    @Binding var provider: ProviderSetting
    var remove: () -> Void

    var body: some View {
        Section {
            Toggle(isOn: $provider.enabled) {
                VStack(alignment: .leading, spacing: 2) {
                    Text(name)
                    Text(provider.enabled
                         ? "Serving every model starting with “\(provider.prefix)”"
                         : "Off — its models run on their equivalents below")
                        .font(Typography.meta)
                        .foregroundStyle(.secondary)
                }
            }
            LabeledContent("Models starting with") {
                TextField("deepseek-", text: $provider.prefix).font(Typography.mono)
            }
            LabeledContent("Endpoint") {
                TextField("https://…", text: $provider.baseURL).font(Typography.mono)
            }
            LabeledContent("Key stored under") {
                TextField("DEEPSEEK_API_KEY", text: $provider.keyEnv).font(Typography.mono)
            }
            LabeledContent("Context window") {
                TextField("0", value: $provider.contextTokens, format: .number)
                    .font(Typography.mono)
            }
            LabeledContent("Equivalents") {
                TextField("mine=theirs, mine=theirs", text: $provider.aliasLine)
                    .font(Typography.mono)
            }
            NoteField(text: $provider.note, about: "this provider")
            Button("Remove this provider", role: .destructive, action: remove)
                .buttonStyle(.borderless)
        } header: {
            Text(name)
        } footer: {
            VStack(alignment: .leading, spacing: 4) {
                Text("The key itself lives in the keychain — General → Provider keys — and never "
                     + "in the config. Under the super.engineering surface the keychain is the "
                     + "only place it can come from at all.")
                Text("The equivalents do double duty: which name the app is asked for while this is "
                     + "on, and which model runs while it is off. Leave the context window at 0 to "
                     + "keep Claude Code's own assumption of 200k.")
            }
            .font(Typography.meta)
        }
    }

    /// The endpoint's host reads better than the prefix, which is a matching rule and not a name.
    private var name: String {
        URL(string: provider.baseURL)?.host()?.replacingOccurrences(of: "api.", with: "")
            ?? provider.prefix
    }
}

private struct LoopSettings: View {
    @Binding var config: Configuration

    var body: some View {
        Form {
            Section {
                LabeledContent("Repository") {
                    TextField("owner/project", text: $config.repo).font(Typography.mono)
                }
                LabeledContent("Base branch") {
                    TextField("main", text: $config.base).font(Typography.mono)
                }
                LabeledContent("Interval") {
                    TextField("30s", text: $config.interval).font(Typography.mono)
                }
                Picker("Surface", selection: $config.ui) {
                    Text("super.engineering — a tab per run").tag("sc")
                    Text("headless — no tab at all").tag("headless")
                }
                NoteField(text: $config.note, about: "this repository")
            } header: {
                Text("The loop")
            } footer: {
                Text("The interval is how often the loop looks at what it already knows. GitHub is "
                     + "polled at most once a minute however small this is: those queries are billed "
                     + "in GraphQL points, and a faster poll once drank the whole hourly budget.")
                    .font(Typography.meta)
            }

            Section {
                Stepper(value: $config.maxParallel, in: 1...max(20, config.maxParallel)) {
                    LabeledContent("Runs at a time", value: "\(config.maxParallel)")
                }
                Stepper(value: $config.maxInFlight, in: 1...max(50, config.maxInFlight)) {
                    LabeledContent("Issues in flight", value: "\(config.maxInFlight)")
                }
                Toggle("An agent in the main worktree takes a slot", isOn: $config.countMain)
            } header: {
                Text("Capacity")
            } footer: {
                Text("Every run is another API quota — start at 1 and raise it once a batch of "
                     + "parallel runs closes cleanly. Issues in flight caps WORK, not labels: the "
                     + "queue can be as long as you like. The main worktree is where you work by "
                     + "hand, so your own tab is left out of the count unless you say otherwise.")
                    .font(Typography.meta)
            }

            Section {
                Stepper(value: $config.ciAttempts, in: 1...max(20, config.ciAttempts)) {
                    LabeledContent("CI fix attempts", value: "\(config.ciAttempts)")
                }
                Stepper(value: $config.reviewRounds, in: 1...max(20, config.reviewRounds)) {
                    LabeledContent("Review rounds", value: "\(config.reviewRounds)")
                }
            } header: {
                Text("Limits, per branch")
            } footer: {
                Text("A branch that spends its limit stops producing work entirely and nobody is "
                     + "told: it waits for a human on the board. Raising one gives every branch "
                     + "more rope; giving one branch its counter back is a command on its own row.")
                    .font(Typography.meta)
            }

            Section {
                LabeledContent("Command") {
                    TextField("scripts/ci-local.sh", text: $config.ciCmd).font(Typography.mono)
                }
                LabeledContent("Commit status") {
                    TextField("local CI", text: $config.ciContext).font(Typography.mono)
                }
                Toggle("Never run the gate twice at once", isOn: $config.ciExclusive)
            } header: {
                Text("The gate")
            } footer: {
                Text("Relative to the repository root, and it receives the worktree as its only "
                     + "argument. With no command, nothing publishes a status and no PR is ever "
                     + "green enough to review. Only this context counts — an Actions check that "
                     + "failed for billing reasons once sent an agent off to fix healthy code.")
                    .font(Typography.meta)
            }

            Section {
                LabeledContent("Queue") {
                    TextField("ready", text: $config.readyLabel).font(Typography.mono)
                }
                LabeledContent("Jumps the queue") {
                    TextField("request", text: $config.requestLabel).font(Typography.mono)
                }
                LabeledContent("Verdict prefix") {
                    TextField("VERDICT:", text: $config.verdictPrefix).font(Typography.mono)
                }
                LabeledContent("Means merge it") {
                    TextField("APPROVED", text: $config.approved).font(Typography.mono)
                }
            } header: {
                Text("Words")
            } footer: {
                Text("The labels live in somebody else's GitHub repository, which may already use "
                     + "its own vocabulary. The verdict is the contract between cto-review's prompt "
                     + "and the dispatcher: change it here and change the prompt too, or neither.")
                    .font(Typography.meta)
            }
        }
        .formStyle(.grouped)
    }
}

/// The roles, and what each costs. A role missing from this list is never dispatched — which is how
/// you turn one off, and why removing one asks for a moment's thought.
private struct RoleSettings: View {
    @Binding var config: Configuration

    var body: some View {
        Form {
            Section {
                ForEach($config.roles) { $role in
                    RoleRow(role: $role, models: ConfigChoices.models(in: config)) {
                        config.roles.removeAll { $0.id == role.id }
                    }
                }
                Button {
                    config.roles.append(RoleSetting(name: "new-role"))
                } label: {
                    Label("Add a role", systemImage: "plus")
                }
                .buttonStyle(.borderless)
            } header: {
                Text("Roles")
            } footer: {
                Text("The model and effort here are what a role runs on when the issue was never "
                     + "estimated. `scales` says which half of the estimate it is paid from when it "
                     + "was. A role telar does not ship a prompt for never runs: it needs a file at "
                     + ".telar/prompts/<name>.md, and removing a role from this list is how you "
                     + "turn it off without deleting anything.")
                    .font(Typography.meta)
            }
        }
        .formStyle(.grouped)
    }
}

/// The `note` of a block: the repository's, a role's, a level's, a provider's.
///
/// It is the one field in this window that nothing in the loop reads. It exists because the config
/// stopped being a file with comments in it: every paragraph explaining why a limit is that number,
/// which incident bought it, why one role stays on a model everything else left, had nowhere to go.
/// Shown last in each block, because it is the answer to a question the values above have raised.
private struct NoteField: View {
    @Binding var text: String
    var about: String

    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            Text("Why").font(Typography.meta)
            // The sentence is the PROMPT and the label is hidden. A `Form` on macOS reads a text
            // field's first argument as its label and puts it in the left column, right-aligning
            // the value against it — so a sentence there came out as a three-line label with the
            // note itself squeezed into the right margin.
            TextField("Why", text: $text,
                      prompt: Text("why \(about) is set up this way — nothing reads this but you"),
                      axis: .vertical)
                .labelsHidden()
                .lineLimit(2...8)
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }
}

private struct RoleRow: View {
    @Binding var role: RoleSetting
    var models: [String]
    var remove: () -> Void

    @State private var open = false

    var body: some View {
        DisclosureGroup(isExpanded: $open) {
            LabeledContent("Name") {
                TextField("auto-implement", text: $role.name).font(Typography.mono)
            }
            // Free text and not a menu: the model catalog belongs to the agent surface, not to
            // telar, and a fixed list here would go stale on the next model.
            LabeledContent("Model") {
                TextField("claude-opus-5", text: $role.model).font(Typography.mono)
            }
            Picker("Effort", selection: $role.effort) {
                ForEach(ConfigChoices.efforts, id: \.self) { Text($0).tag($0) }
            }
            Picker("Cadence", selection: $role.cadence) {
                Text("always — whenever the dispatcher wants it").tag("always")
                Text("daily").tag("daily")
                Text("weekly").tag("weekly")
            }
            Picker("Paid from", selection: $role.scales) {
                ForEach(ConfigChoices.scales, id: \.self) {
                    Text(ConfigChoices.label(forScales: $0)).tag($0)
                }
            }
            NoteField(text: $role.note, about: role.name.isEmpty ? "this role" : role.name)
            HStack {
                Spacer()
                Button("Remove \(role.name.isEmpty ? "this role" : role.name)", role: .destructive, action: remove)
                    .controlSize(.small)
            }
            .padding(.top, 2)
        } label: {
            HStack(spacing: 8) {
                Image(systemName: Role.symbol(role.name))
                    .font(.system(size: 11))
                    .foregroundStyle(.primary.opacity(0.7))
                Text(role.name.isEmpty ? "unnamed" : role.name).font(Typography.body)
                Spacer()
                Text(summary)
                    .font(Typography.meta)
                    .foregroundStyle(.primary.opacity(Typography.metaOpacity))
            }
        }
    }

    private var summary: String {
        var parts = [role.model, role.effort].filter { !$0.isEmpty }
        if role.cadence != "always" && !role.cadence.isEmpty { parts.append(role.cadence) }
        if !role.scales.isEmpty { parts.append(role.scales) }
        return parts.joined(separator: " · ")
    }
}

/// The complexity scale. The level IS the position, so this is the one list in the app where the
/// order is the meaning — moving a row up makes that size cheaper.
private struct ComplexitySettings: View {
    @Binding var config: Configuration

    var body: some View {
        Form {
            Section {
                ForEach(Array($config.levels.enumerated()), id: \.element.id) { index, $level in
                    LevelRow(level: $level, position: index + 1,
                             models: ConfigChoices.models(in: config),
                             move: { offset in move(index, by: offset) },
                             remove: { config.levels.removeAll { $0.id == level.id } })
                }
                Button {
                    config.levels.append(ComplexityLevel(label: "cx/new"))
                } label: {
                    Label("Add a level", systemImage: "plus")
                }
                .buttonStyle(.borderless)
            } header: {
                Text("Complexity, cheapest first")
            } footer: {
                Text("An issue carries one of these labels and the loop spends accordingly. The "
                     + "level is the ORDER of this list — there is no number to set — so moving a "
                     + "row changes what that size costs. The definition beside each one is what "
                     + "every estimating agent reads, and the only thing keeping two of them from "
                     + "calling the same issue different sizes.")
                    .font(Typography.meta)
            }
        }
        .formStyle(.grouped)
    }

    private func move(_ index: Int, by offset: Int) {
        let target = index + offset
        guard config.levels.indices.contains(target) else { return }
        config.levels.swapAt(index, target)
        for i in config.levels.indices { config.levels[i].level = i + 1 }
    }
}

private struct LevelRow: View {
    @Binding var level: ComplexityLevel
    var position: Int
    var models: [String]
    var move: (Int) -> Void
    var remove: () -> Void

    @State private var open = false

    var body: some View {
        DisclosureGroup(isExpanded: $open) {
            LabeledContent("Label") {
                TextField("cx/3-small", text: $level.label).font(Typography.mono)
            }
            VStack(alignment: .leading, spacing: 4) {
                Text("What it means").font(Typography.meta)
                TextField("a contained change plus its test", text: $level.what, axis: .vertical)
                    .lineLimit(2...4)
            }
            LabeledContent("Deciding, model") {
                TextField("claude-opus-5", text: $level.planModel).font(Typography.mono)
            }
            Picker("Deciding, effort", selection: $level.planEffort) {
                ForEach(ConfigChoices.efforts, id: \.self) { Text($0).tag($0) }
            }
            LabeledContent("Building, model") {
                TextField("claude-sonnet-5", text: $level.model).font(Typography.mono)
            }
            Picker("Building, effort", selection: $level.effort) {
                ForEach(ConfigChoices.efforts, id: \.self) { Text($0).tag($0) }
            }
            NoteField(text: $level.note, about: level.label.isEmpty ? "this level" : level.label)
            HStack(spacing: 8) {
                Button { move(-1) } label: { Label("Cheaper", systemImage: "arrow.up") }
                Button { move(1) } label: { Label("Dearer", systemImage: "arrow.down") }
                Spacer()
                Button("Remove", role: .destructive, action: remove)
            }
            .controlSize(.small)
            .padding(.top, 2)
        } label: {
            HStack(spacing: 8) {
                Text("\(position)")
                    .font(Typography.meta)
                    .foregroundStyle(.primary.opacity(0.45))
                    .frame(width: 14, alignment: .trailing)
                Text(level.label.isEmpty ? "unlabelled" : level.label).font(Typography.mono)
                Spacer()
                Text("plan \(level.planEffort) · build \(level.effort)")
                    .font(Typography.meta)
                    .foregroundStyle(.primary.opacity(Typography.metaOpacity))
            }
        }
    }
}

extension Configuration {
    /// Only ever reached by a binding whose draft is already there. It exists so the fields below
    /// can write into a plain value instead of every one of them unwrapping an optional.
    static let empty = Configuration(
        repo: "", base: "main", interval: "30s", maxParallel: 1, maxInFlight: 1,
        ui: "sc", countMain: false, ciAttempts: 3, reviewRounds: 3,
        ciCmd: "", ciContext: "", ciExclusive: true,
        readyLabel: "ready", requestLabel: "request",
        verdictPrefix: "VERDICT:", approved: "APPROVED", roles: [], levels: [])
}
