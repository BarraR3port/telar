# Providers

How to route a role — or a complexity level — to an Anthropic-compatible endpoint that is not
Anthropic.

A `provider` is somewhere else that answers the Anthropic API, and the models it serves. telar
still launches `claude`; what changes is the endpoint that binary talks to. That is the whole
trick: the hooks, the run log, the transcript and `telar usage` keep working exactly as they do
against Anthropic's own endpoint. DeepSeek is the provider this has been built and measured
against; anything that answers the same API fits the same block.

Pointing a role or a level at one of a provider's models is the entire change:
`"model": "deepseek-v4-pro"` routes that work there, and nothing else has to know.

> New here? Start with [getting started](getting-started.md) and
> [configuration](configuration.md); this page assumes a loop that already runs.

## A provider is keyed by a model prefix

A provider claims every model whose name starts with its `prefix`. The longest matching prefix
wins, so one block can serve a whole family and another override a single model inside it.

It is keyed by a model prefix — not named per role — because the model name is the only thing that
survives into the transcript. Nothing Claude Code writes records the endpoint a turn was served
by, and `telar usage` has to tell the endpoints apart hours later, from the transcript alone.

What makes this safe is that DeepSeek's endpoint answers with its **own** model name: a request
that asked for `claude-opus-5` comes back saying `model: "deepseek-v4-pro"`, and that is what
lands in the transcript. Re-check this before adding a second provider — one that echoed the
requested name back would have every one of its tokens priced as the model it impersonated.

## The block

Providers live in `~/.telar/config.json`, usually once under `defaults` so every repository on the
machine inherits them. A repo that names its own `providers` overrides the machine's; an explicit
`"providers": []` means *this repo has none*, which is a different answer from not naming the key
at all.

```json
"providers": [{
  "prefix": "deepseek-",
  "enabled": true,
  "base_url": "https://api.deepseek.com/anthropic",
  "key_env": "DEEPSEEK_API_KEY",
  "context_tokens": 1000000,
  "sc_alias": {
    "deepseek-v4-pro": "claude-opus-5",
    "deepseek-v4-flash": "claude-sonnet-5"
  },
  "note": "why this endpoint is here, for whoever finds it later"
}]
```

| key | what it is |
|---|---|
| `prefix` | Required, unique. The matching rule: every model starting with this is served here. |
| `enabled` | The switch. Absent means **on** — a provider nobody asked to disable is one somebody wrote down on purpose. See below for what *off* actually does. |
| `base_url` | The endpoint. Must be an `http://` or `https://` URL. |
| `key_env` | The name of the variable the API key is read from — never the key itself. The key does not belong in the config; see the next section for where it does. |
| `context_tokens` | The model's real context window. Optional; zero leaves Claude Code's own assumption alone. |
| `sc_alias` | How to ask the app for one of these models, as `mine: theirs` pairs. Needed only under `ui = "sc"`; empty means the provider works headless only. |
| `note` | Read by nothing. It is where the reasoning outlives whoever wrote the block. |

**Why `context_tokens` exists.** Claude Code knows the context window of every model it ships with
and assumes 200k for anything else. A routed model with a million-token window is therefore
auto-compacted at a fifth of it: context thrown away that never had to be, and paid for twice —
once to summarise it, again to re-read the summary. Claude Code says so in the turn's log, which
is the one place nobody reads. Left at zero, the assumption stands, and that is the right default:
telar must not invent a window for a model whose real one nobody wrote down.

**Why `sc_alias` exists.** Under `ui = "sc"` telar does not launch the agent — the app does, and
the app validates models against its own catalogue. So a routed model is asked for under an
Anthropic name and the provider maps it back at the other end. The mapping is the provider's and
cannot be guessed, which is why it is written down: DeepSeek serves v4-pro for any `claude-opus-*`
and v4-flash for everything else, so there are exactly two rungs — not the six the complexity
scale has.

## The switch: `enabled = false` is not "unroutable"

Turning a provider off does not break the config that names its models. `Resolve` swaps each of
its models for the Anthropic model its own `sc_alias` already declares as the equivalent: the
roles and the levels keep saying `deepseek-v4-pro`, and the loop runs `claude-opus-5` until the
switch comes back on. That is what makes it a switch somebody will actually use — turning DeepSeek
off by hand would otherwise mean editing seven levels and a role block, and turning it back on
means editing them all again.

A model the disabled provider has **no alias for** is left alone: telar was never told what it is
equivalent to, and choosing a substitute would spend somebody's money on a model they never named.

The swap is applied once, where the model is chosen, so the board, the log and the run's record
all name the model the turn really ran on. The app flips the switch from
**Settings → Projects → Providers**.

## Where the key comes from

The key is looked for in the **environment first** and the **macOS keychain second**, and that
order is deliberate: a key exported into a shell is somebody saying "this run, this key", and the
stored one is the standing answer. Reversed, a single `telar run` could never override what the
app saved.

The keychain item is service `dev.telar.provider`, and its account **is** the environment
variable's name (`DEEPSEEK_API_KEY`) — not a name of its own. One vocabulary across the config's
`key_env`, the shell and the keychain: three places that have to agree about a secret, and
inventing a fourth name for it is how they stop agreeing.

The app writes the item from **Settings → General → Provider keys**, encrypted, once for every
repository on the Mac. It is stored so a daemon that starts at login — or works while the screen
is locked — can still read it.

Two operational details worth knowing:

- **The read has a five-second deadline.** telar shells out to `security(1)`, and a binary that is
  not on the item's access list makes macOS raise a dialog. On a daemon in the background nobody
  is looking at it, and without the deadline the launch of a turn would block until somebody
  noticed. Answering **Always Allow** on that dialog is what stops it happening twice — and a
  reinstalled `telar` binary can ask again, which is why the environment variable has to keep
  working as the way out.
- **The key is checked at the launch, not when the config is parsed.** A daemon started before its
  secrets were exported is not a broken config, and refusing to adopt one would stop the whole
  loop over a single role's endpoint. What it must not do is launch anyway — an unauthenticated
  turn comes back as an opaque failure hours later — so a run with no key fails at the launch,
  naming both places it looked.

## The two launch paths

### Headless

The daemon launches `claude` itself and hands it the routing in its environment:
`ANTHROPIC_BASE_URL`, the key as both `ANTHROPIC_API_KEY` and `ANTHROPIC_AUTH_TOKEN` (endpoints
disagree on which they read, and a variable the server ignores costs nothing), and
`CLAUDE_CODE_MAX_CONTEXT_TOKENS` when `context_tokens` is set.

### `ui = "sc"`

The app launches the agent, and it never sees the daemon's environment — so the routing has to be
waiting in the worktree before the session starts. telar writes it into the run's worktree as
`.claude/settings.local.json`: per-directory, it outranks the user's own settings, and it is the
scope conventionally kept out of git. The file is merged, never written over, so a human's own
local settings in that scope survive.

The key is **never written to the worktree**. `apiKeyHelper` in that file is a *command* — it
reads the keychain when the session needs the key — so what lands on disk is an instruction, not
the secret. This is also why the keychain is not optional under `sc` the way it is headless: the
app's agent never sees the daemon's environment, so a key that is only exported in a shell cannot
reach it. A run in that state is refused at the launch — with the message pointing at the app's
settings — rather than left to 401 mid-turn.

The model itself goes out under its `sc_alias` name, because the app only accepts models from its
own catalogue; a routed model with no alias is refused at the launch (or run the repo headless).
The board still shows the real model: the run's record carries the role's, not the alias.

This path is measured, not assumed: a session started in a routed worktree with no `ANTHROPIC_*`
in the shell answered from DeepSeek, and its transcript recorded `deepseek-v4-pro` — which is what
keeps `usage` honest.

## What it costs, and who counts it

`telar usage` reads Claude Code's own transcripts, and the transcript records the model the
endpoint actually answered with — so routed turns are priced as what they were.

**Claude Code's own cost figure is wrong for a routed turn**: it prices the alias it asked for.
Its `modelUsage` said `claude-opus-5` while the transcript said `deepseek-v4-pro`. When the two
disagree, the transcript — and therefore `telar usage` — is the number to trust; the app's session
tab is the one to distrust.

**Cache pricing is per provider**, as multiples of each provider's own input rate:

| provider | cache read | cache write (5 min TTL) | cache write (1 h TTL) |
|---|---|---|---|
| anthropic | 0.10× | 1.25× | 2.00× |
| deepseek | 0.033× | free | free |

DeepSeek charges nothing to *write* its cache: it caches by prefix on its own, with nothing to ask
for. Its Anthropic-compatible endpoint ignores `cache_control` entirely — but the cache still
happens, and a repeated prefix comes back as `cache_read_input_tokens` (about a thirtieth of a
miss) with the input collapsed. A turn that reports no cache at all is reporting the truth and is
priced as the full input it was.

**DeepSeek bills by the clock.** Full price during 01:00–04:00 and 06:00–10:00 UTC, half price
outside those windows. The rates telar ships (from 2026-08-16, when DeepSeek replaced one flat
price with the two), in dollars per million tokens:

| model | peak in / out | off-peak in / out |
|---|---|---|
| deepseek-v4-pro | 1.32 / 3.96 | 0.66 / 1.98 |
| deepseek-v4-flash | 0.44 / 1.32 | 0.22 / 0.66 |

Because a rate can change between two messages that land in the same daily bucket, every message
is priced at its own timestamp as the transcripts are read — cost is never derived from token
totals afterwards. A model telar has no price for is still counted in the token totals,
contributes nothing to the cost, and is listed under `unpriced` so the report says it is
understating itself.

## A worked example: routing a level

The shipped DeepSeek block is the one above. The part that surprises people is not the block — it
is what routing a *level* does.

A `[[role]]`'s `model` is its **fallback**, not a guarantee: it is used only for work nobody
estimated. An issue carrying a complexity label runs the role on that level's pair instead. So
`plan_model` on a level is, in practice, cto-review's model — it is the only role with
`scales = "plan"` — and pointing a level's `plan_model` at a routed model sends the one role that
**merges** to another provider while its own block still reads `claude-opus-5`. That is not
hypothetical: it shipped on 2026-08-14, and a green PR was reviewed on a routed model before
anybody noticed.

An intention spread over eight places — one role block and seven levels — needs one place that
shows the result of all eight. There are two:

- **`telar dry`** prints, under each job, the model it would *actually* run on, where the pair
  came from (`from cx/4-medium`, or `from the role`), and a warning when that is not what the role
  declares:

  ```text
  cto-review → cto-124 BRANCH=claude/issue-116 PR=124
      deepseek-v4-flash medium · from cx/3-small ⚠️  not claude-opus-5, which is what the role declares
  ```

- **`telar config`** prints the config the daemon is running by. Its providers section shows each
  endpoint, its key variable, its window and its per-model aliases — with a `⏸ off` line when the
  switch is off — and under each role it lists exactly the levels that take that role across
  providers.

To try a routed pairing once, without touching the issue or the config:

```bash
telar run cto-review PR=42 BRANCH=claude/issue-42 COMPLEXITY=cx/6-xlarge
```

---

See also: [roles and prompts](roles-and-prompts.md) · [the app](app.md) ·
[configuration](configuration.md) · [troubleshooting](troubleshooting.md) ·
[README](../README.md)
