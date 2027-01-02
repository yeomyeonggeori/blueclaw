# Overview

blueclaw is a self-hosted meta-harness: a Go daemon that runs agent harnesses on behalf of the several people who share one machine. The harness does the agent's work. blueclaw executes each requester's tool calls as that person's own unprivileged POSIX user, carries questions to the person who must answer them, and writes every step of every task to a durable event ledger in Postgres.

> [!WARNING]
> blueclaw is pre-alpha. The interfaces, the wire grammar, the configuration keys and the database schema change without notice, and there is no release or upgrade path between commits. Pin a commit and expect to read diffs.

## Why it exists

A company that runs one agent on one machine usually runs it as one Unix account. Every person who talks to it then shares one home directory, one set of files and one view of every secret, and nothing records which person authorized which side effect. blueclaw makes those people different people to the operating system. The harness decides what to call; blueclaw decides who the call runs as, whether it runs at all, and what is written down.

## What it is

- A harness runs an agent loop for the person at its terminal. A meta-harness runs harnesses, and owns what a single harness lacks once many people share it: connectors, identity, POSIX isolation, the task store, approvals, the tool catalog, capabilities, memory and delivery.
- The harness port exposes the agent loop through one Go method, `agentcontract.Harness.RunTurn`. The default harness is [bluecollar](https://github.com/yeomyeonggeori/bluecollar); an ACP agent, Claude Code, Codex or Antigravity can take its place.
- When a good harness already does something, blueclaw leaves the job to it. A feature that only works by reaching inside one harness belongs in that harness.
- POSIX ownership and mode bits decide what a tool call may touch. The runtime has no executable allowlist or denied path prefix, and its prompt does not tell the model which paths it may use.

## What it is not

It is not an agent, a model or a chat client. It does not sandbox the agent from the machine; it separates the people using the machine from each other, and a container or VM around it composes with that. There are no binary releases: you build it from source.

blueclaw is the meta-harness inside [InternKim](https://intern.kim).

## Where to go next

- [Quickstart](#quickstart) builds the daemon and drives a task over HTTP.
- [Architecture](#architecture) shows how meta-harness, harness and contract divide the work.
- [Concepts](#concepts) defines tasks, approvals, policy, skills and memory.
- [Boundaries](#boundaries) states the security model in detail.
- [Operations](#operations) covers configuration, the database and deployment.

# Quickstart

### Requirements

Go 1.26, [Bun](https://bun.sh) 1.3 for the TypeScript packages, Postgres, and a language model endpoint that speaks the OpenAI chat completions API. The bundled harness and the memory store are git submodules, so clone recursively:

```bash
git clone --recursive https://github.com/yeomyeonggeori/blueclaw.git
cd blueclaw
go build ./...
```

### Configure

`config/runtime.standalone.example.json` names every model, the database and the key as references such as `${BLUECLAW_MODEL}`, and the loader fills each one in from the environment at boot. A reference whose variable is unset stops the daemon and names the variable. `.monkeys` at the repository root holds the values:

```ini
@standalone
OPENROUTER_API_KEY
BLUECLAW_MODEL_ENDPOINT=https://openrouter.ai/api/v1
BLUECLAW_MODEL=meta/muse-ember
BLUECLAW_EMBEDDING_ENDPOINT=http://127.0.0.1:18095/v1
BLUECLAW_EMBEDDING_MODEL=google/embeddinggemma-2
BLUECLAW_DECISION_ENDPOINT=https://openrouter.ai/api/alpha/decisions
BLUECLAW_DECISION_MODEL=~typesafe/jev-latest
BLUECLAW_DATABASE_URL=postgres://blueclaw:blueclaw@127.0.0.1:5432/blueclaw?sslmode=disable
```

[monkeys](https://github.com/eastriverlee/monkeys) keeps `OPENROUTER_API_KEY` in the operating system's keychain (`monkeys remember @standalone OPENROUTER_API_KEY` stores it once) and sets all of them for one command. Without it, export the same variables. Embeddings are computed on the same machine and the key is never sent to the embedding server. Start it with llama.cpp b11476 or newer and the Q8_0 file of `ggml-org/embeddinggemma-2-GGUF`:

```bash
llama-server -m embeddinggemma-2-Q8_0.gguf --embeddings --pooling mean \
  --host 127.0.0.1 --port 18095 -c 2048 -b 2048 -ub 2048 -ngl 0
```

The endpoint is the base URL, and blueclaw posts to `/v1/embeddings` under it. For `embeddinggemma` models it wraps each query and document in the model's prompt template; vectors are 768-wide. A model entry names the variable that holds its key with `apiKeyEnvironment`; `apiKeyPath` reads a key file instead, and an entry may name only one of the two.

One OpenRouter key reaches all three models. The decision model answers the closed questions about each inbound message and each turn's plan. [Kev](https://github.com/jaredpalmer/kev) serves the same API on your own machine: point `BLUECLAW_DECISION_ENDPOINT` at its `/v1/systemone` and set `BLUECLAW_DECISION_MODEL` to `kev-latest`. A 4B chat model served locally is not enough, since intake asks the chat model for answers in a fixed schema that small models break.

Copy `config/policy.example.json` to `policy.json` and add the people who may use the daemon. Each person needs a `personID`, `emails`, and the `circles` they belong to:

```json
{
  "personID": "00000000-0000-0000-0000-000000000002",
  "displayName": "Alex",
  "emails": ["sample@example.com"],
  "circles": ["member"]
}
```

`company.timeZone` in the same file sets the clock that schedules and relative dates read.

### Start the daemon

```bash
monkeys run go run ./cmd/blueclaw --runtime config/runtime.standalone.example.json --policy policy.json
curl -s localhost:8081/admin/api/health | jq '.status, .languageModel, .protocolIdentity.passed'
```

Without `--runtime` and `--policy` the daemon reads `runtime.json` and `policy.json` from `$BLUECLAW_HOME`, then `$XDG_CONFIG_HOME/blueclaw`, then `~/.blueclaw`. The embedded migrations run at boot. The listen address comes from `baseURL` (the standalone example uses port 8081; with no `baseURL` it is `127.0.0.1:8080`).

A model that fails to initialize shows in `languageModel.error`; health answers 503 and the task workers stay stopped while the HTTP surface stays up for diagnosis.

### Ask it something

The `api` connector needs no chat platform. Send a message as a person from your policy, then read the reply:

```bash
curl -s -X POST localhost:8081/connectors/api/events -H 'content-type: application/json' \
  -d '{"conversationID":"dm:api:sample@example.com","messageID":"m1","senderID":"sample@example.com",
       "replyTargetID":"dm:api:sample@example.com","prompt":"What is the capital of Australia?"}'

curl -s 'localhost:8081/agent/api/replies?conversationID=dm:api:sample@example.com'
```

A reply arrives within seconds. Messages that arrive before the previous one's task starts running are read together as one turn; one that arrives while it runs is decided against it (see [The path of one message](#the-path-of-one-message)).

### Turn on per-person isolation

This step needs Linux. Until `terminal.posixHelperPath` is set, the daemon cannot act as anyone, and tools that touch the workspace as the requester fail closed. Build and install the setuid helper:

```bash
go build -o /usr/local/bin/blueclaw-posix-helper ./cmd/blueclaw-posix-helper
sudo chown root:root /usr/local/bin/blueclaw-posix-helper
sudo chmod 4755 /usr/local/bin/blueclaw-posix-helper
```

Set `terminal.posixHelperPath` to that path and restart. The daemon then creates one Linux user per person and one group per circle at every boot. An external harness (`acp`, `claude-code`, `codex`, `antigravity`) refuses to run without this step.

### Send work as two people

With the helper in place, address two people from your policy:

```bash
for sender in sample@example.com example@example.com; do
  curl -s -X POST localhost:8081/connectors/api/events -H 'content-type: application/json' \
    -d "{\"conversationID\":\"dm:api:$sender\",\"messageID\":\"m2\",\"senderID\":\"$sender\",
         \"replyTargetID\":\"dm:api:$sender\",\"prompt\":\"Write your name to a file in your home directory.\"}"
done
```

The two runs execute as different Linux users with different `0700` home directories, and neither can read the other's file.

### Watch it from a terminal

```bash
go build -o blueclaw-cli ./cmd/blueclaw-cli
./blueclaw-cli --base-url http://127.0.0.1:8081
```

`blueclaw-cli` reads the admin API. Its four screens (switched with `1`–`4` or `tab`) list task runs, replay one run from its ledger, list the approvals waiting on a person (`y` confirms the held call, `a` confirms every held call in that task, `n` cancels), and report which harness is running and whether calls run as the requester. Run without an enrolled daemon, it walks through setup and can manage a local Postgres for you (`internal/enrollment`).

# Architecture

blueclaw is split into three parts that compile against each other.

| Part | Owns | Where |
|---|---|---|
| Meta-harness (blueclaw) | connectors, policy, identity, POSIX isolation, task store, approvals, tool catalog, capabilities, memory, delivery | this repository |
| Harness | the agent loop: run a turn and report what happened | bluecollar at `.dependency/bluecollar`, or an external agent through `internal/acpharness` and `internal/cliharness` |
| Contract | the types both sides compile against, and the harness port | the blueprotocol module at `.dependency/blueprotocol` |

bluecollar and blueprotocol are separate repositories pinned as submodules and pulled in through `replace` directives in `go.mod`. Only `internal/defaultharness` imports bluecollar; everything else compiles against blueprotocol. Building with `-tags nobundledharness` leaves bluecollar out of the binary; `agent.harness.name` must then name an external harness. `go.nobundled.mod` is `go.mod` without the bluecollar lines, so `go build -modfile=go.nobundled.mod -tags nobundledharness ./...` works with `.dependency/bluecollar` absent. Tests in `internal/architecture` and `cmd/blueclaw` fail if bluecollar creeps back in, if the two module files drift, or if blueclaw and bluecollar pin different blueprotocol revisions.

```text
  chat platform (via chatd) / HTTP / ACP client
            |
            v
  blueclaw daemon
    connectors · intake · policy · task store · approvals · tool catalog · POSIX projection
            |
            +-- agentcontract.Harness --+-- bluecollar over ACP (Go, served in process)
            |                           +-- ACP or CLI agent, started as the requester
            |
            +-- tool execution --> blueclaw-posix-helper --> the requester's UID, GID and groups
```

### The Worker build

`GOOS=js GOARCH=wasm go build ./cmd/blueclaw` makes the daemon as a WebAssembly module for a Cloudflare Worker, from the same source. Three packages differ between the builds. `internal/computer` starts every program the daemon runs, with `os/exec` on a machine and by asking the Worker in this build, so the agent works on a computer in both and the Worker decides which one. `internal/store/postgres` opens its connections through the Worker's sockets. `internal/app` listens on a port on a machine, and here it takes each request from the Worker, so the whole HTTP surface is reachable without a port.

The Worker sets `globalThis.blueclawWorker` before it starts the module. `internal/workerhost` is the only package that reads it.

| Member | Answers |
|---|---|
| `connect(address)` | a socket with the shape of [`connect()` in `cloudflare:sockets`](https://developers.cloudflare.com/workers/runtime-apis/tcp-sockets/) |
| `serve(handler)` | nothing. The daemon calls it once it is ready, and the Worker keeps `handler`, which takes a [`Request`](https://developer.mozilla.org/docs/Web/API/Request) and answers a promise of a `Response` whose body streams |
| `start(commandLine, options)` | a promise of a process with the shape of [`exec()` on a container](https://developers.cloudflare.com/durable-objects/api/container/), once the computer it runs on is awake |

The Worker also registers a `database/sql` driver named `sqlite` for the memory store. Until one is registered, opening a person's memory fails with an unknown driver.

### The harness port

```go
type Harness interface {
	RunTurn(context.Context, AgentTurnRequest) (AgentTurnResult, error)
}
```

The host opens the task run and hands the harness an `ExistingTaskRunID` to settle, so a first turn is recorded the same way whichever loop ran it. Everything else the host needs (events, cancellation, run lookup) it takes from the task store.

Deciding whether an inbound message becomes a task at all is host policy. One call to the decision model answers the closed questions about a message: who it is addressed to, whether it wants words back, whether it asks for work and how much, whether it follows on from a running task, and whether it only asks that task to stop. `internal/inboundengagement` asks them, the work in the words of `agentcontract.WorkQuestion` that the harness planner would otherwise use. The state names the tools the requester's launch would be given, so the model can tell work it can be asked for from chat. The host then hands the agent the facts of the turn, the judged work among them as `DecidedWork`, and the agent plans the rest without asking it again. A message about an open task leaves the work to the planner, which sees the goal. blueclaw does not call bluecollar's turn router.

### The path of one message

1. Ingress: A connector persists the raw event, resolves the sender to a person in the policy, and refuses accounts the policy does not know.
2. Decision: Addressing is one of four outcomes: ignore, react only, reply, or react and reply. A message that is only an image is described by a vision model first.
3. A message during the work: If a task of the person's is running in the message's thread, the message is written into that run as `task.steer.requested` and no second task starts. The run reads it at its next step: a model call in flight is cut short, a tool already running is left to return. The decision of step 2 also says whether the message only asks to stop. If it does, the run is recorded as `task.stop.requested` with the message's ID and ends at once, its tool included, exactly as the stop button ends it. A direct message is written into the run before the decision is asked, so no correction waits for it; in a room, or where a company rule can block a message, the decision comes first, because words meant for a colleague or barred by the rule must not reach the run. A decision that fails leaves a direct message with the run, and a room's message waits and is decided again. A message the run ended without reading is answered by the next turn, on the decision already made.
4. Launch: `TaskLauncher.Launch` (`internal/agentruntime/task_launcher.go`) runs eight steps, each recorded as an event so a failure names its step: resolve the requester's email, build the conversation's artifact manifest, provision the requester's workspace, build the tool set, audit the tool registry, load memory, carry out an approved call, run the turn.
5. Delivery: The result is enqueued in the connector outbox and delivered.

### Choosing a harness

`agent.harness.name` selects the loop, and `internal/harnessselection` is the only place a harness is named.

| Name | What runs |
|---|---|
| `bluecollar-acp` (default) | the bundled agent served over ACP like any other harness |
| `acp` | any [Agent Client Protocol](https://agentclientprotocol.com) agent at `agentCommandPath` |
| `claude-code` | the `claude` CLI in headless mode |
| `codex` | the `codex` CLI |
| `antigravity` | the `agy` CLI |

An external harness changes where the agent runs, how it reaches tools, and how the outcome is known. It starts inside the requester's POSIX identity. It reaches the catalog over MCP at `/harness/tool-catalog` with a session token revoked when the turn ends; agents that advertise MCP over HTTP get the endpoint directly, and the rest get a stdio server (the daemon binary in `mcp-tool-catalog` mode) that proxies to it. Because an ACP turn ending or a CLI exiting says nothing about whether the work was done, `internal/turnoutcome` decides the status from the agent's final message and the catalog tools that actually succeeded.

A later turn of the same run, such as the one an approval resumes or the first after a restart, continues the agent's own conversation from the ledger. `harness.session_opened` records each session a harness opens that it can reopen. A command-line agent is resumed with its own resume arguments. An ACP agent that advertises `sessionCapabilities.resume` is sent `session/resume`, and one that advertises only `loadSession` is sent `session/load`, whose replayed history is not read as this turn's output. When reopening fails, the new session's record carries `resumeFailure`. An agent that advertises neither, bluecollar among them, starts a new session every turn and is handed its context by the host.

Every harness is briefed by `internal/turnbriefing.Prompt`: the standing instructions, who the agent is and who is asking, the time, memory, the host instruction carrying the requester's persona, and the facts of the turn (the visible conversation and its attachments, a scheduled run, the active goal, the prior task, a pending question, the workspace). The facts are described by `agentcontract`. A harness that reads the structured request and describes them itself, as bluecollar does, is not handed them a second time.

`internal/acpharness` also refuses ACP's own filesystem and terminal methods, which pushes file and shell work onto the catalog. Tools an agent runs inside its own process are answered yes and recorded as `harness.tool_permitted` or `harness.tool_refused`; the POSIX identity is the limit on those.

### Serving ACP

blueclaw can also be the agent. Started with `--acp-socket <path>`, it serves ACP on that unix socket, recreated at start with mode `0660`. The socket takes its group from the directory it is created in (on Linux, a setgid one), so the directory decides which account reaches the agent. `--inbound acp` makes ACP the only path that admits a message, and `POST /connectors/<platform>/events` then answers 409. See [ACP sessions](#acp-sessions).

# Concepts

## Connector

A connector is the adapter that turns one platform's message into the normalized event the runtime handles.

The platforms the protocol knows are `api` and `buzz` (`protocol/generated/json-schema/connector-platform.schema.json`). Every inbound event arrives at `POST /connectors/<platform>/events` with the same body:

```json
{
  "conversationID": "opaque-conversation-id",
  "messageID": "opaque-message-id",
  "senderID": "opaque-sender-id",
  "replyTargetID": "opaque-reply-target-id",
  "prompt": "current user message",
  "context": {
    "messages": [{ "speaker": "admin", "text": "previous visible message" }],
    "hasMoreBefore": true,
    "historyCursor": "opaque-history-cursor"
  }
}
```

The `api` connector identifies the sender by email and serves replies at `GET /agent/api/replies?conversationID=`. Messenger platforms go through `chatd`, the TypeScript bridge in `chatd/`, which holds the platform credentials, normalizes inbound messages and renders outbound replies. It ships adapters for Buzz and Mattermost. `connectors.chatd` configures it (`endpoint`, default `http://127.0.0.1:18090`; `timeoutSecond`; `enabledPlatforms`), and a platform listed in `enabledPlatforms` beyond the protocol's own is registered with a warning.

`webhook.post` (`channelID`, `webhookName`, `message`, `sendID`, `sentAtSeconds`) writes what an outside service sent into a Buzz channel. It is signed by a key of its own, `CHATD_BUZZ_WEBHOOK_PRIVATE_KEY`, with a `webhook` tag naming the webhook, and a host without that key answers `400`. The same `sendID` and `sentAtSeconds` make the same event, so a call carried twice leaves one message. The key holds the channel's `writer` seat, which posts and reads nothing; `person.channel.webhooks.allow` gives it that seat, signed by the owner or admin who asks. Its messages start no run and take no mentions. Every reader shows the webhook as the author: `webhook.name` beside the message in `person.*` and `message.search` answers, `authorName` on an arrival, and, in the context a turn reads, a speaker that says the text is from an outside service. A refusal that a later try would meet again answers `{"refusal": "archived"}` or `{"refusal": "refused"}`; anything else fails the call.

Loopback is open to every process on the machine, including commands run as a requester, so the host services tell each other apart from those commands by a token only their accounts can read. chatd will not start without `CHATD_SERVICE_TOKEN_PATH` and answers `401` to any `/v1/platform/*` call whose `Authorization: Bearer` is not that file's token; it sends the same token to blueclaw's connector door, to admind and to the relay. When the runtime document names `serviceTokenPath`, the daemon sends it to chatd and answers `401` on `/admin/api/*` (except `/admin/api/health`), `/connectors/*`, `/agent/api/*` and `/debug/*` to a caller without it. The operator terminal reads it from the same runtime document.

### Durability

Inbound events persist in `raw_event` with a `pending`, `running`, `succeeded` or `failed` status, and replies enqueue into `connector_outbox`. Background workers claim stale rows with retry and backoff, and a duplicate inbound event returns the stored result instead of running again. Two weeks after a message arrived (`expires_at`), the retention job empties its row and its replies of everything that was said and leaves the ID, so the same message is still recognised. A message still waiting to be handled or answered is left alone until it is.

## Task run

A task run is the durable record of one unit of work, from intake to its final reply.

A run has one of nine statuses: `planned`, `running`, `waiting_user_input`, `waiting_approval`, `blocked`, `interrupted`, `completed`, `failed`, `cancelled` (declared in bluecollar's `agentcontract/task_run.go`). Every transition goes through `TransitionTaskRun`, which records a transition event.

Restarts are explicit. Runs left in flight by a restart or a crash are interrupted at boot, and interrupted runs are claimed for auto-resume exactly once. A stale-task sweeper and a retention job run under `internal/scheduler`.

What a run read and wrote goes before the run does. Three days after a run completes, the retention job reduces it to its summary (`internal/runsummary`): the request, the answer, which tools ran and how each ended, the files they named, and what each model call cost. Tool inputs and results, turn inputs and model exchanges are deleted, and the run is marked `blueclaw.run_content.expired`. A run that failed, was cancelled or has not ended keeps everything. The run itself goes after 14 days, and so does a model call that belongs to no run.

What a run says is for the person who asked for it. `GET /admin/api/run`, `/run/detail`, `/run/llm-call`, `/run/turn-input` and `/connector/events` take a `viewerEmail` and `viewerIsAdmin`. An administrator who is somebody else gets `runsummary.ForAnotherPerson`: who asked, when, the status, which tools ran and how each ended, and the cost, with `isContentWithheld` set. An exchange or a turn input of such a run is refused, and a received message is read whole by its sender alone. A call that names no viewer is the host itself, which holds the service token and the database, and reads everything.

An administrator asks for one run with `POST /admin/api/run/content/request`. The agent asks the requester in their direct conversation, in a message a model words from who asks and what the run was asked to do, with the messenger's approve and reject buttons beneath it and the `pageURL` the caller gave. A request that reaches nobody answers 503 and is not recorded. A press settles the request without starting a run or asking a model, and only the requester's press counts. `POST /admin/api/run/content/answer` is the same answer given on a page. Either way the question closes and the agent tells the administrator. Request and answer are events of the run (`internal/runsharing`), so the record says who asked, who agreed and when, and the latest word decides. The requester can take an agreement back, and it ends with the run.

`POST /admin/api/tool-results/forget` takes a `requesterPersonID` and a `toolNamePrefix`. In every run of that person that called a tool whose name starts with the prefix, it deletes those calls with their inputs and results, the run's turn inputs, the long tool answers stored beside it and its recorded model exchanges, then every stored part nothing refers to any more. A run that has ended is then left with the events `EventsAForgottenRunKeeps` (`internal/task/forgotten_run.go`) names: where it came from, what the person wrote, what the agent said and how it ended. Every other event goes, so a new kind of event is forgotten without anyone listing it. A run still under way keeps the rest of its record, which it needs to go on, and the retention job forgets it on its next pass after the run ends. The endpoint answers how many runs, calls and model exchanges it forgot. The host calls it when a person disconnects an external server, whose tools share the server's name as their prefix.

No work starts until the clock is trusted. A machine without a battery-backed clock boots on the last time it recorded, and a run started then reads the wrong today. The clock is trusted once the Linux kernel reports it synchronized, or once one of the `https` model endpoints answers with a `Date` within a minute of it. Other systems keep a battery-backed clock, and theirs is trusted as it is. A doubted clock with no `https` model endpoint to witness it can never be confirmed, so work starts at once and the log says so (`clock.unverifiable_starting_work`). The right instant still names the wrong day in the wrong zone, so work also waits until the policy carries a loadable `company.timeZone` (`clock.company_zone_unknown_holding_work`); the company record always has one, and admind writes it into the policy once it can read it. Until then the scheduler claims nothing, connector messages wait in the inbox, ACP prompts wait, and the sweepers and auto-resume have not started. `GET /admin/api/quiesce` reports `quiesced` meanwhile, and the log names each witness and how far off it was (`clock.untrusted_holding_work`).

Within a run the model works in steps. A step either calls a tool, speaks to the requester, or fails the task; a final reply closes the task and must cite the observations that prove the work happened (the completion gate in bluecollar).

## Event ledger

The event ledger is the append-only list of events that belong to one task run.

Every model call, tool call, approval, tool exposure decision and launch step lands in it, which makes it the place to reconstruct what happened. Event names follow a fixed grammar declared in bluecollar's `agentcontract/task_event_name.go` and generated into `protocol/` as `task-event-name`: for example `tool.<name>.requested`, `tool.<name>.result`, `approval.hold_opened`, `approval.hold_spent`, `agent.instructions_loaded` and `llm.call`.

A tool call is recorded by whoever executed it, in the one shape `agentcontract.ToolCallRequested` and `ToolCallResult` define. A harness that exchanges its ledger with the host, as bluecollar does, is that ledger's author: the host mirrors what it sends and replays it on resume, so its tool records are its own. For any other harness the host records each catalog call it executes for the requester, and each call it carried out after an approval. A harness's own tools, such as an external agent's shell, run where the host cannot see them and leave no tool record. Readers of the ledger, such as the check that stays quiet when the agent already answered the conversation, read that shape and nothing harness-specific.

`GET /admin/api/run/detail?taskRunID=<id>` returns a run with its ledger. `isViewersOwn` says whether the named viewer asked for the run, and `canAskForContent` whether they may ask its requester to share it now.

## Approval

An approval is a person's answer to a tool call the host held before it ran.

The gate belongs to the host. `approvalgate.Gate.TurnGate` is installed as the `ToolCallGate` on every harness's tool set, so every harness meets the same gate on the same calls. A call is held when its descriptor sets `RequiresApproval`, or when the tool's input schema declares an `approvalRequired` field and the call sets it. An `external_send` that lands in the conversation being answered proceeds without asking: `targetType` `currentThread` or `currentChannel`, a `channel` named by the current channel's ID, or a `directMessage` with no recipient asked from the requester's own direct conversation. A turn that arrived on no conversation answers none, so a scheduled run's sends are answered by its schedule. Every call the gate lets through without a question still carries a hold, opened and decided by the rule that let it through (`"source"` `answered_conversation`, `requester_only` or `schedule`), so capabilityd is handed evidence for every approval and judges none itself. A delegated turn cannot ask and is denied. The question is worded by bluecollar's `approval.Worder`, which the gate is handed as a `holdrecord.QuestionWorder`; the gate adds the target it resolved and the choices it computed, since only the host knows them, and a call already approved on the exact input, by a hold the harness asked, runs without a second question.

A held call pauses the run in `waiting_approval` and records `approval.hold_opened` with the exact call. The wait is the person's, so it counts against no budget: the host times a tool only after its gate lets the call through, a harness does not time the catalog calls the host executes, and a tool the gate can hold is published with `isHostGated` so a harness can stop its own turn clock. The question the person sees is written by the model. The gate posts it where the person is as an ordinary message, with its buttons or its hand-over link, and returns the call as held, so the turn ends there and nothing waits inside the tool call. The run is parked: the pending hold in the ledger is all that remembers the question. An answer resumes the run once. Before the resumed turn starts, the launch step `carry_out_approved_call` reads the ledger: when the run's latest hold is approved and unspent, it invokes that exact call through the tool set, the gate spends the hold, and the turn is handed the result as a carried-out call, so the model never repeats it. A call the model makes with other input is a new approval.

Every message a person sends reaches blueclaw as a prompt, and one function, `SessionTurn.AnswerParkedQuestion`, reads the ledger for a run parked for that person in that placement: the question's thread, or the conversation it was asked in. A pressed button settles on its option when its interaction ID and key match exactly, with no model reading. Typed words are read once by `approvalreply.DecisionModelReader` into one of the offered option keys or `none`. A key goes to `Gate.SettleAnswer`, which claims the run with `AdvanceAnsweredTaskRun` so two readers of one answer resume it once, and the chosen option is the held call's result: approving runs the call, declining returns that it was not done, a labelled choice or the person's own words return that answer, and a deferring choice writes its schedule. `none` closes the hold as moved on and runs nothing; the message is then an ordinary turn that sees the parked run as its active goal, so intake continues it, revises it or starts a new task. A continued run is told, as the held call's result, that the requester replied without choosing and the call was not run. A new task closes the parked run with no notice. A reply outside the placement, or from anyone else, is never read. A call with no connector event in its context, such as one from an MCP client that reaches the tool catalog outside any turn, asks in the requester's direct conversation on their first messenger account, the one a scheduled briefing is delivered to.

A schedule asks once, when it is set up: `schedule_create` asks the requester, reading the instruction and cadence back. Its runs ask nobody. A call a run makes that needs approval, once a run or many times and for whatever tools the instruction needs, is answered by the schedule before any question is worded. The schedule runner launches the run with a standing approval, which the launcher writes to the run's ledger as `approval.standing_granted` (granted by the schedule's creator); the gate reads that grant, opens the call's hold and decides it with the grant's source (`approval.decided` with `"source":"schedule"`), and capabilityd redeems that hold as it would the requester's own answer. No conversation name or run flag decides it, and a resumed run keeps its grant. The run is the requester's (`RequesterPersonID` is the schedule's creator, with their access), so nothing it does reaches past what that person may do. A run asks only when its ledger holds no grant from its requester.

A requester with no such account, or a conversation that cannot be opened, cannot be asked. The hold is rejected, the call is refused with a result the model reads, and `approval.unreachable` records why. One placement holds one open question: posting a question closes the same person's older pending hold there as moved on, closes its card with no choice, and cancels its run. A parked question waits 24 hours. The stale sweeper (`scheduler.StaleTaskSweeper`) is the only clock: it rejects the pending hold with the source `expired`, records `task.stale_expired`, fails the run and sends the requester one model-worded notice.

A restart re-awaits nothing, because nothing was waiting. A pending hold whose question was never posted (no `approval.question_posted` for it) is posted once, at start for a messenger thread and on `session/load` for an ACP session. The admin approval endpoint takes `approverEmail` and refuses with 403 unless it names the run's requester, the same rule a reply follows. It settles through the same `SettleAnswer` and resumes the run as a restart resume, which carries the approved call out the same way. An approval of a hold that offers choices is refused, since only the requester can choose.

An approval answers the one call it was asked about: nothing carries it to another call, another target or another run. Each hold has an id, `approval.decided` and `approval.hold_spent` name the hold they settle, and only an approved, unspent hold answers an identical call. A call that leaves the process on an approval carries the hold's id and its run's id to capabilityd, which redeems it at `POST /admin/api/held-call/redeem` before it runs anything. Redemption refuses unless that run holds the call, the run's requester is the call's requester, the requester approved the hold, the approved input is the call's input and tool, and the hold has never been redeemed; it records `approval.hold_redeemed`, so one approval carries out one call.

A capability's `target.resolve` answer may carry `choices`, each a `key` and an optional `startsAt` instant. The person is then asked to pick one of them or cancel, in the order given, and the reply is read against exactly those options (carried on the `approval.hold_opened` record). A choice without `startsAt` runs the call now. A choice with `startsAt` runs nothing now: the gate writes a once schedule of the person who approved it, carrying the approved call in its `approved_call` column (`approval.deferred`), and the model is told the schedule's ID and time.

An `ask_input` question may carry a `card`, one A2UI Express block, in place of `choices`. Before holding it, the gate has the conversation's chatd adapter compile it (`card.compile`, `chatd/src/card.ts`), against the basic catalog cut down to the components the messenger draws. A refusal goes back to the model as the tool's failure and names what to fix, and outside a messenger conversation a card is refused outright. The hold offers each Button's event as a choice, and an event named like one of the gate's own answer keys is refused, since pressing it would approve or decline the question instead of answering it. chatd posts the compiled surface in an `a2ui` tag beside the `ask` and `option` tags, and a press answers with the values its event's context names, which `ask_input` returns beside the pressed label.

A catalog server may answer a call with a question for the person before carrying it out: `input_required` in MCP 2026-07-28, holding one `elicitation/create` form. blueclaw declares that it can show such a form to every server it calls. The gate opens a hold on the exact call, keeps the server's request and its opaque `requestState` in the hold's `serverQuestion`, and posts the server's name, message and options as they were written; no model words the question or answers it. When the call was already running on an approval, the launch ends there and the run is parked again. The person's pick goes back with the same input and the same `requestState`. Words that pick none of the options move on from the question, and a schedule's standing approval does not answer it. A form that asks for more than one pick from one list, or a plain confirmation, is refused as the tool's failure, naming its fields. The server's words follow the requester's language, sent as `Accept-Language`.

## Policy

The policy document is the list of people and circles blueclaw serves, and the source every identity is derived from.

It is the file passed as `--policy`. People carry a `personID`, `emails`, `circles` and `isAdmin`. Circles carry a `circleID`, a `workspaceDirectoryPath`, and optional `memberCircles` naming circles that belong to them. `resourceAccess` maps resources to actions and circles. The validator (`internal/policy/policy_validator.go`) checks IDs, emails, duplicates, circles (at most 10 per person), channels, resources and retention.

At boot the daemon projects the policy into a read-only `person` table and into POSIX users and groups (see [POSIX identity](#posix-identity)). The admin API validates, saves and reloads it (`/admin/api/policy/*`) and invites or removes people (`/admin/api/people/*`).

## Persona

The persona is three JSON documents that say who the agent is, how it carries itself, and how one person wants to be worked with.

| Document | Where | Carries | Read |
|---|---|---|---|
| `identity.json` | workspace root | the names the agent answers to (the first is how it introduces itself), an optional handle, a role, an emoji, an introduction | once, into the standing instructions and the turn briefing |
| `soul.json` | workspace root | what it holds to, what it never does, how it works, a tone, a language policy | once, into the standing instructions |
| `private/people/<personID>/.internkim/user.json` | the person's home, owned by their POSIX user | what they want to be called, what they want known, preferences, tone, language, `morningBriefing`, `weeklyReport` | at every launch, read as that person through the helper |

Each is validated against a JSON Schema in `internal/persona/schema/` with `additionalProperties: false`, item and length ceilings, and a pinned `schemaVersion`. A document the schema refuses is restored from its backup in `.blueclaw/state/persona-backup`. A tone's register names one of the speech levels in `internal/persona/schema/registers.json`, and the agent reads it as that level's Korean name and English style, each with an example sentence.

The agent reads and edits only the requester's `user.json`, through the capability tools `persona_profile_get` and `persona_profile_update`, which the host answers through these endpoints. The admin endpoints `/admin/api/persona/user` and `/admin/api/persona/agent` require a signed assertion in `X-Blueclaw-Memory-Assertion`: an HMAC-SHA256, keyed by the file at `memory.adminAssertionKeyPath`, over the method, the full request URI and a payload holding the reader, an expiry at most 60 seconds ahead and the body's SHA-256. An unsigned or invalid request is denied. Seeding the agent documents never overwrites an existing file, and an agent update cannot change the soul.

## Tool

A tool is a descriptor bound to a handler, and every behavior the runtime applies to a call is read from the descriptor.

A `toolcontract.ToolDescriptor` declares its namespace and policy resource, a `SideEffectClass`, whether it needs approval and what a grant covers, whether it needs the requester present or their own device, its visibility, its idempotency, whether its result can serve as completion evidence, and a result contract. Nothing dispatches on a tool's name.

The side effect classes are `none`, `read`, `computation`, `state_change`, `workspace_write`, `external_write`, `approval`, `connect`, `destructive`, `external_send`, `external_publish`, `local_file` and `platform_reply`.

### The catalog

The kernel tools are `read`, `write`, `edit`, `bash`, `file_read`, `file_preview`, `file_delete`, `file_deliver`, `plan`, `equip`, `skill_search`, `skill_add`, `skill_remove`, `ask_input`, `conversation_history`, `memory_search`, `memory_remember` and `memory_forget`. Capability tools are added from the capability service's catalog at runtime. `docs/tool-catalog.md` is generated from the registering code with what each description costs.

At most 15 extension tools are offered to the model at once (`toolcontract.MaxExtensionCallableToolCount`); kernel tools come on top. What does not fit is reported as a dropped group in the exposure event.

### Registration

Providers register through `toolcontract.RegisterProviders`. A trusted provider that fails to load fails registration; an external provider that fails, or whose names collide with a registered tool, is quarantined and reported. A descriptor missing a required field, a model-visible tool without a result contract, or an object schema that does not set `additionalProperties: false` is rejected.

Keep input schemas shallow and portable across model providers: string-only enums, no `$ref`, no exotic `format`, with enumerated numbers stated in the description and checked by the runtime. The runtime does not enforce all of this; the harness rewrites `integer` to `number` and fills empty `properties`, and nothing rejects `const`.

## Skill

A skill is a directory with a `SKILL.md` that teaches the agent a workflow, loaded only when a task needs it.

Skills come from three roots: `<workspace>/.agents/skills`, which people manage with `skill_add` and `skill_remove`; a bundled root at `/workspace/skills` (overridden by `BLUECLAW_BUNDLED_SKILLS_PATH`) that cannot be written or shadowed; and the installed plugins at `BLUECLAW_PLUGIN_SKILLS_PATH`, read as `<plugin>/skills/<skill>/SKILL.md`. A plugin's skill is named `<plugin>:<skill>`, so it never shadows a skill from another root or another plugin. The frontmatter keys read are `name`, `description`, `metadata.kim.intern.tool-references`, `kim.intern.requires-environment` and `kim.intern.requires-any-file`. `allowed-tools` is ignored: tool descriptors own policy, and only `tool-references` makes a skill depend on tools. The text `<skill>` in a body is replaced with the skill's install directory.

A skill whose required environment variables or files are missing is set aside when the host reads it, and logged as `skill.environment.missing` or `skill.file.missing`. Its tools are judged for each run instead, against every catalog the run's session carries: the runtime's own, capabilityd's, the record's and each external server's. A run whose session lacks a tool the skill names is not offered the skill, and `skill.tools.missing` names the requester, the skill and the tools. A plugin's `SKILL.md` over 15,000 bytes or 300 lines is set aside whole and logged as `skill.document.oversized`. A document is read once and kept: every turn looks at each file's size, time and identity, and reads again only the ones that changed.

### Progressive disclosure

The decision model is asked, for each skill and each message, how likely the skill is to help, from its name and description alone. Thousands of skills in plugins of their own cost it about four requests, since a plugin with nothing the message needs is passed over whole (bluecollar's [Tools and the kernel](https://github.com/yeomyeonggeori/bluecollar/blob/main/DOCS.md#tools-and-the-kernel)). Thousands in one directory are asked about one by one, which took sixteen requests for 3,840. The prompt carries the `SKILL.md` body of every skill it finds likely whose tools are callable, likeliest first, up to 120,000 bytes; a likely skill past that, or one whose text could not be read, is named with what it is for. The bundled agent is offered skills as MCP resources on the tool catalog's connection, so thousands travel as what they are for and only the chosen ones as text. `equip` asks the same question mid-run about the need the agent describes, over tools and skills together, and each skill it finds is read once and recorded as `agent.skills_read`. `skill_search` lists the skills the requester may use, says how many a long list leaves out, and reads one by its exact name. The selection is recorded in `agent.instructions_loaded` with each skill's decision and reason and each source's path, size and SHA-256.

Every `SKILL.md` body a turn selects is charged on every step of that turn. Keep a normal skill under 8 KB and a complex artifact skill under 12 KB, and put long references, scripts and assets in `references/`, `scripts/` and `assets/` beside it to be read or run when the task needs them. blueclaw enforces a size limit only on a plugin's `SKILL.md`, as above.

### What a skill's scripts get from the host

Every `bash` command runs with three things a script may use and the model never writes. A script that finds none of them is on another host and carries on without them.

| Variable or file | What it holds |
| --- | --- |
| `SKILL_TASK_CONTEXT` | the path of `task-context.json` in the task's directory: the requester, the task's date in the company's time zone, the request's wording, each attachment with its path when it is on disk and the text the host read from it, and every record tool call that answered in this task with its input, result and the files it kept |
| `SKILL_HOST_URL`, `SKILL_HOST_TOKEN` | the script host, granted to this one command and revoked when it exits. `POST /decide` takes a decision request (state, questions, optional named images) and answers it with the decision model. `POST /generate` takes a system text, a prompt, optional images and a JSON schema, and answers with the medium tier's JSON. `POST /tools/<name>` calls a record tool as the requester, under the same policy and file keeping as the model's own call. Each answer is recorded in the ledger as `script_host.answered` with its model and cost |
| `<file>.meta.json` | written beside a file a script made. `file_deliver` passes its `holds` to the check that judges the delivered file against the request and its `notes` to the reply, and ignores it when the file is newer than it. A `refusal` stops the delivery: no file in that call goes out, and the model receives the refusal as a retryable failure, with the images its `pictures` name by path to look at |
| `kim.intern.delivery-check` | a key under `metadata` in a bundled skill's `SKILL.md`: a command, relative to the skill's directory, that `file_deliver` runs on every file it delivers, as the requester with the variables above and the file's path as its last argument, before it reads the file and its `<file>.meta.json`. The check may rewrite both. A check that fails does not stop the delivery; the reply is told the file went out unchecked and why |

## Memory

Memory is what the agent keeps about the people it serves between tasks, stored by [bluememo](https://bluememo.intern.kim), which blueclaw embeds as a Go module pinned at `.dependency/bluememo`.

Each subject has one SQLite file in a protected directory of its own: a person at `private/protected/<personID>/memory.db`, a circle at `circles/<circleID>/.protected/memory.db`, and the company at `shared/.protected/memory.db`. The service writes every file on its subject's behalf. A person reads under their own POSIX identity through `blueclaw memory-read`, so the files they may open are the ones whose group they are in, and a recall the kernel refuses fails rather than coming back empty.

Memories are layered. A person's memory stands on the circles they read and on the company's, and a circle's stands on the company's. A statement a layer beneath already holds is not written again. When a finished run is remembered, what its tools answered is one more layer beneath: the record it read and the changes it made already live in the systems that answered, so a statement restating them is not kept. A recall reads the whole stack in one pass, nearer layers first, and the service reinforces each recalled memory in the file that holds it.

Around the store, `internal/memory` does the following:

- Finished, failed and cancelled runs are remembered unless `memory.extractionDisabled` is set, into the requester's own memory. A run that called a tool an external server answers is not, and records `memory.extraction_skipped`; what the person asks the agent to keep through `memory_remember` is kept as usual.
- A message the gateway judges worth keeping is remembered in a layer whose readers are exactly the people in the conversation (`memory.LayersReadByExactly`): the company's for a room everyone is in, a circle's for a room of exactly its readers, the person's own for a conversation with them alone. A room holding anyone outside that set, or anyone the directory does not name, is offered no layer. A message kept for nothing else gets a 📝 reaction once it is kept. `memory.extractionDisabled` turns this off too.
- Launch recalls the prompt and records `memory.recall_injected`, or `memory.recall_failed` with the reason. A recall gives the embedding of its query half of its time. When the vector is late or refused, memory is ranked by wording alone and `degradedReason` says why, and a record source is asked without `candidates`.
- Every recall also asks each record tool whose descriptor sets `recallSource`, as the requester, so what the requester may read now in the company's record arrives beside memory without being copied into it. Such a tool only reads, and takes and answers the recall contract in `protocol/` (`recallSourceInputSchema`, `recallSourceResultSchema`). Launch puts its facts after memory's and records `memory.record_recall_failed` when a source refuses; `memory_search` answers them as `records`. The runtime also keeps an embedding index of each source under `.blueclaw/state/record-index.db`: every five minutes per requester it lists, as them, what changed (`changedAfter`), and a recall passes the source the entries that rise above the source's `frame` as `candidates`, by 0.10 at launch and 0.05 in `memory_search`. The index only orders; the source answers the candidates the requester may read. A listing that fails is reported on that requester's next recall.
- `memory_remember` stores one sentence and reports what it created, superseded or reinforced; `memory_forget` accepts only memory IDs that `memory_search` returned in the same task, never a record.
- Embeddings use `languageModel.embedding.model` (falling back to `memory.embeddingModel`), `google/embeddinggemma-2` at 768 dimensions unless the configuration names another. They go through the capability service, or straight to `languageModel.embedding.endpoint` when it is set; an endpoint that answers another width is refused. A model or width change re-embeds existing memories in the background as soon as the daemon starts, retrying every minute while the embedding service is unreachable; recall skips a memory until its row is re-embedded.

## Capabilities

A capability is an operation a separate service performs on the agent's behalf, such as sending a message, changing a calendar, or running a model.

blueclaw stays provider-neutral. It asks for a capability and passes an `executionMode` (`device`, `remote` or `auto`, default `auto`); the capability service decides where it runs. Descriptors mark tools that need the requester present (`requiresUserPresence`), and those are not registered for a run nobody attends, such as a scheduled one.

The `capabilities` block names the service: `endpoint` or `unixSocketPath`, plus `timeoutSecond`, how long one request may take. A tool whose descriptor names its own `timeoutSecond` is held to that instead: the invoke request carries it, and the tool registry stops waiting five seconds past it, so the service can answer first that the tool did not finish in time. A tool that names none is bounded by the block's `timeoutSecond`. The request and response shapes are Zod contracts in `protocol/` (`capability-descriptor`, `capability-registry-response`, `tool-invoke-request`, `tool-invoke-response`). A deployment without the block reports `capabilityd: not_configured` in health and runs without capability tools and capability-routed models. Embeddings do not need it: with `languageModel.embedding.endpoint` set, memory and skills both embed through that endpoint.

## Schedule

A schedule is a task that runs on its own at a set time.

Schedules live in the `schedule` table and are polled every `scheduler.taskSchedulePollIntervalSecond`. The admin API lists, creates, updates, cancels and deletes them (`/admin/api/schedule/*`).

A run happens within 15 minutes of its time or not at all. A run that reached its own conclusion is that occurrence's outcome, even when it failed or ended `blocked` with work undone: its notice goes to the requester once, with any file it made, and the schedule moves on to its next time, since running it again would answer the same way and repeat whatever it already did. Only a launch the runtime could not make is retried, with backoff, while that window is open. When the window closes without a run, because the daemon was down, the clock was untrusted or every launch failed, nothing runs late: the occurrence records why (the last attempt's error, or that none started), the model words a notice to the requester, and the schedule moves on.

A schedule that carries an approved call is marked run before its run starts, so a daemon that stops halfway never runs it twice. The run carries out exactly that call before the model takes a step, and the schedule's own approval answers it, the way it answers any call a schedule's runs make. Such a schedule is always a once schedule, which the database enforces, and `schedule_update` refuses to change it; cancelling it cancels the call.

### Briefings

A briefing is a managed schedule per person, one of each kind, kept in `briefing_schedule` beside the `schedule` row it owns. Each kind is configured in `user.json`, in the company time zone, and changes only through `persona_profile_update`; the generic schedule endpoints cannot edit it.

| kind | setting | default | skipped when |
| --- | --- | --- | --- |
| morning | `morningBriefing` | `{"enabled": true, "time": "08:00"}`, daily | the task and event lists hold nothing |
| weekly | `weeklyReport` | `{"enabled": true, "day": "friday", "time": "12:00"}` | the person has no task this week |

A briefing run may call only `task_list`, `event_list`, `conversation_history`, `memory_search` and `persona_profile_get`, and is delivered through the outbox under an occurrence key so it arrives once. A briefing that misses its window is reported like any other run, and the next one runs as usual.

## Learning

Learning is a background review that turns finished work into learned skills.

It is off until enabled in `/admin/api/agent-learning/settings`. The worker checks every minute and reviews only when no foreground task is active, at least five minutes after the last observation and an hour after the last review, at most three times per UTC day. A batch holds at most 20 experiences from a single audience and 96 KiB of evidence, so evidence never crosses between audiences. Each experience keeps the request, how the task ended and an excerpt of every ledger event, with the excerpt budget split evenly so the write a task ended on is kept as surely as the reads before it. A task that called a tool an external server answers is never an experience.

Each experience is linked to the same person's previous request in the same conversation on the same messenger within a day, so the reviewer sees a correction next to the work it corrects. That pair is the evidence it looks for: what the agent did against what the person wanted, a reference no benchmark supplies. The reviewer answers with a closed schema: `keep`, `create`, `revise`, `replace` or `retire`, citing 1 to 20 evidence IDs. A change then has to survive a rehearsal. The cited requests, and up to three other recent requests from the same person, run again through the real launcher with the current learned skills and with the proposed ones. A rehearsal keeps a ledger of its own, runs reads as the requester, and holds every other call, recording what it would have done. A judge model compares each pair blind and reads the person's next request as what they wanted. A pair is judged only when the changed skill reached the agent in it, which the ledger records as a selected skill or a skill the agent read. A verdict needs two pairs, the candidate shown first in one and second in the other, to agree; a split, or an improvement the second pair could not reach, counts as no change, while a harm the second pair could not reach stands. The change is adopted when a rehearsal of the evidence got better and none got worse, and a retirement when none got worse; a rehearsal that could not run leaves the change unadopted. Each review record keeps its trials and the reason. A change the store cannot keep, because the limit is reached or a version moved, ends the review unadopted with that reason, which the next review reads. Every model call a review makes is recorded on the task it served, with the purpose `learning.review`, `learning.rehearsal` or `learning.judgment`.

Only the bundled harness rehearses, because an external harness answers tool calls through a gate of its own; under any other harness nothing is adopted. A learned skill's state is `offered` when it is active and was adopted through rehearsal, `retired` when it was retired after that, and `unverified` when it was learned before rehearsal existed. Only offered skills are used, both among the skills the agent chooses from on every turn and through `skill_search`, and only they count toward the limit of 20; an unverified skill cannot be restored. An adopted skill keeps its trials: each rehearsed task, its role, the verdict and the judge's reason. The agent is told to say in its reply when one shaped what it did, so a wrong one is corrected like any other mistake. Each skill is capped at 8 KiB and 300 lines and keeps its newest 10 versions. The store keeps 100 skills; a new one makes room by dropping the skill retired longest ago, history and all, and never drops one in use or protected. Operators list, retire, restore and protect learned skills and read the soul history under `/admin/api/agent-learning/*`.

## ACP sessions

An ACP session is a conversation an ACP client holds with blueclaw acting as the agent.

`session/new` and `session/load` read `_meta["kim.intern/session"]`, which carries the requester (`email`, `personID`, `name`, `callingName`, `handle`) and the addressing (`platform`, `conversationID`, `conversationType`, `replyTargetID`, `isThread`, `responseLanguage`); a session without a requester or conversation is refused. `session/new` for a requester the policy does not name yet waits until a policy reload names them, and ends only when the client cancels the request; `session/load` refuses one at once. Each `session/prompt` reads `_meta["kim.intern/message"]`, whose `answeredChoice` (`interactionID`, `key`) names the button when the message is a press of one, passes the same engagement gate the connectors use, and launches a task. The attachments its `context.inputAttachments` names are imported into the requester's workspace through that platform's chatd adapter before the task starts, the way a connector turn's are, so the turn reads a picture from its inbox path and never fetches the messenger's address itself. While the turn runs, its conversation is told the agent is typing through the same adapter, on the connector rule: a direct message or a mention shows it at once, any other message once the gate lets it in. What the conversation is waiting on is settled through the connector runtime too: a message that answers the agent's question resumes the run that asked it, and the turn's outcome is delivered by the connector's reply rules, and a message that deserves only a reaction gets the reaction the gate chose and no turn. A run waiting on an approval is left to `session/request_permission`. Progress goes out as `agent_thought_chunk` and tool calls, the reply as `agent_message_chunk` with each attachment as a resource link: its name, a `file:` URI of its workspace path, and its `mimeType` and `size` when known. The file's bytes never travel over the socket; a client reads the file as the requester, through the workspace, before it posts it.

A held call on an ACP turn parks like any other: the question is an `agent_message_chunk` whose delivery is marked `isFinal`, and blueclaw sends no `session/request_permission`. The answer is the person's next `session/prompt`, read as above. A question that hands a browser over carries `handoffID` on its delivery; the client opens that hand-over for the session and reports its end with `_kim.intern/handoffEnded` (`sessionId`, `handoffID`, `optionKey`), which settles the parked run on that option without a reading and resumes it once. A report that names no parked hand-over of the session's requester, or an option the question does not offer, is refused. When the requester declines the hand-over in words or moves on from it, blueclaw sends the client the notification `_kim.intern/handoffClosed` (`handoffID`), and the client closes the hand-over without reporting back. When the choices are answers to an `ask_input` question, the person's own words are an option too: the text is recorded on the run as the answer (`ask.choice_answered`), and `ask_input` returns it instead of a picked option. A harness that asks its own `session/request_permission` of blueclaw parks the same way: the harness is answered cancelled, the turn ends, and its repeated call after the answer finds the approved hold.

A reply counts as sent when the client says it reached the person. Each `agent_message_chunk`, a reply or a parked question, carries `_meta["kim.intern/delivery"]`: a `deliveryID`, and the `replyTargetID` of the thread it belongs in, so a client with no prompt open still posts it in the right place. A reply's delivery also carries `reply`: what the chatd adapter would send `reply.send` beside the words, such as the reply kind, the failure it reports, and the question it asks with its options. The client posts the words with chatd `reply.send` and `reply` spread into the request, so a reply looks the same in the messenger whichever way it left blueclaw. A checkpoint's `agent_thought_chunk` carries the turn's delivery too, without `isFinal`, and the client sends no report for it; the delivery is what lets the client place the checkpoint among the turn's tool calls. The client answers each one with `_kim.intern/delivered` (`deliveryID`, `messageID`) or `_kim.intern/undelivered` (`deliveryID`, `reason`). Only `delivered` records `connector.reply.sent`, with the posted message ID as the dispatch ID. An `undelivered` report, a closed connection, or a minute without a report records `connector.reply.failed` with the reason. An approval question is recorded the same way under the reply kind `approval_question`. When the turn a delivery belongs to is over, answered or not, blueclaw sends the notification `_kim.intern/deliveryEnded` (`deliveryID`), and the client stops showing that turn's work. A run resumed by the end of a hand-over has no prompt open, so this is the only way the client learns it. `internal/acpsession/client_contract.json` lists these names for clients written in other languages to check against, and a test fails when it disagrees with the Go declarations.

# Boundaries

## POSIX identity

The POSIX identity is the Linux user and groups a person's tool calls run as, derived from the policy.

| Policy object | Linux object |
|---|---|
| person | `bc_person_<shortID>` user with a primary group of the same name |
| circle | `bc_circle_<circleID>` group |
| everyone | `bc_shared` supplementary group |
| service internals | `blueclaw` user |

Names are lowercased, reduced to `[a-z0-9_-]` and capped at 31 characters, with a hash suffix when normalizing lost information, so two people cannot collide onto one account (`internal/security/posix_identity.go`). The `admin` circle is not projected to a group; admin authority is a policy concept.

UIDs and GIDs are allocated from 100000 upward through a persisted table, which also adopts existing `bc_` users and groups, so a person keeps the same numeric identity across restarts and file ownership does not drift. Resolving an identity fails closed: an unknown user or group is an error and never falls back to the daemon's own identity.

On macOS the helper creates identities through `dscl` and `dseditgroup` and reads accounts from Directory Service; projected people get `/usr/bin/false` as a shell and are hidden from the login window. On Linux it uses `useradd`, `groupadd` and `usermod`. A circle group that the policy no longer declares and no `circles/<id>` folder still uses is deleted on the next sync (`groupdel`, or `dscl -delete` on macOS); a folder kept because it still holds something keeps its group.

## Workspace layout

The workspace is the directory tree under `terminal.workspaceRootPath` where people and the service keep their files.

| Path | Owner:group | Mode |
|---|---|---|
| `private/people/<personID>` and its `artifacts/` and task temporary directory | the person | `0700` |
| `shared` | `blueclaw`:`bc_shared` | `2755` |
| `shared/cache`, `shared/cache/dependencies/*` | `blueclaw`:`bc_shared` | `2775` |
| `circles/<circleID>`, `private/protected/<personID>`, `circles/<circleID>/.protected`, `shared/.protected` | `blueclaw`:the subject's group | `2750` |
| `private`, `private/people`, `private/protected`, `circles` | `blueclaw`:`blueclaw` | `0711` |

A protected directory holds what the service writes on a subject's behalf, such as their `memory.db`. The service writes it and the subject's group reads it. A person's sits outside their home because the service cannot pass through a `0700` directory it does not own.

`.blueclaw/` holds the daemon's state, logs, configuration and identity map. It appears in no projected entry, so it is never handed to a task user.

A circle's directory exists to hold its protected directory, so its members read it and only the service writes it. A conversation works in the requester's home whether it is direct or a group, and anything shared beyond one person goes through the data room. `shared/cache/dependencies` is for package caches alone: the `bun`, `go`, `pip`, `uv` and `cargo` caches point there, so it must never hold source or private files.

## Command execution

Command execution is how a tool call becomes a process running as the requester.

`CommandGuardrailService.BuildCommandPlan` (`internal/security/command_guardrail_service.go`) builds the plan and rewrites it to invoke the helper:

```text
blueclaw-posix-helper exec --uid <uid> --gid <gid> --groups <gids> --cwd <dir> -- <argv>
```

The helper is installed `root:root 4755` and accepts only a real UID of `root` or `blueclaw`. It calls `setgroups`, `setgid` and `setuid` in that order, then `exec`s with the environment it was handed, after which the process is the requester and cannot regain privilege. Its other commands are `capabilities`, `sync` (apply the projected users, groups and modes), `reconcile-home`, `fs` (one filesystem operation, after the same drop) and `forget-projected-identities`, which only root may run and which removes every `bc_person_*` user and every `bc_person_*`, `bc_circle_*` and `bc_shared` group before a computer is given to another company.

File tools are the same path. `read`, `write`, `edit`, `file_delete` and the rest build a shell command and run it through the requester's shell (`internal/agentruntime/requester_shell.go`), starting in the requester's `$HOME`, so tilde expansion, globs and relative paths behave as they would at that person's prompt.

### The environment

A command never inherits the daemon's environment. The child environment starts empty, takes `HOME`, `TERM` and `LANG`, copies only the names the workspace owns from what the call requested, and derives `HOME`, `TMPDIR` and the `XDG_*` paths from the resolved identity. A credential the daemon holds has no path into a task's shell, and there is no list of sensitive names to keep current. External agent CLIs are started the same way.

## What is not enforced

blueclaw has no executable allowlist, no denied command list, no denied path prefix, and no prompt instruction telling the model what it may not touch.

A command the requester may not run fails at the kernel, as it would for that person at a shell. Every such list would be a second copy of permissions the kernel already enforces, and it would go stale and block work the person is entitled to do. Inside the requester's permissions the agent may install a package, walk the filesystem or run a build without asking.

`TerminalConfiguration` has nine fields: `mode`, the sandbox provider, `workspaceRootPath`, `posixHelperPath`, `timeoutSecond`, `outputMaxBytes`, `sessionMaxCount`, `allowNetwork` and `allowInteractiveShell`. None is a list. The guardrail's checks are structural:

| Check | Where |
|---|---|
| refuses to execute when the daemon is effectively root | `BuildCommandPlan` |
| resolves the working directory against the workspace root | `resolveWorkingDirectoryPath` |
| builds the environment from the identity and gives it the agent's own `PATH`, the one its supervisor started it with | `sanitizeEnvironmentVariables`, `applyPOSIXEnvironment` |
| caps the timeout | `timeoutSecond` |
| requires bubblewrap when `terminal.mode` is `sandbox` | `BuildCommandPlan` |

Two things in this path look like string filters and decide nothing: shell argument quoting is serialization, and matching stderr classifies a command that has already failed into a diagnostic code.

Effects that leave the machine, such as sending a message, are judged by a person at the [approval](#approval) gate.

## Capability authorization

Capability authorization is the per-person check on which capability operations a requester may invoke.

POSIX decides what a process may touch on this machine. It cannot decide whether a person may send a message as the company or change a shared calendar, because those effects happen in the capability service with that service's authority. `internal/access` (`CanAccess`) is consulted before capability and record catalog tools are exposed, and it is the only per-person authorization on those operations. It sits in front of the service's socket; moving the decision into the service that performs the effect is open work.

## Known gaps

These are the places where the boundary above does not hold as stated.

- With `terminal.posixHelperPath` empty there is no projection. Requester tools fail closed, and any command the guardrail still runs runs as the daemon user.
- The virtual-session scripted harness (`internal/defaultharness/e2e/virtual_session.go`) uses `DirectWorkspaceActorFactory`, which has no projection, because one scenario in one workspace has no second person to isolate. A deployment must never use it.
- The POSIX separation tests need root and an installed helper, so an ordinary `go test ./...` skips them. They run on Linux and macOS when `BLUECLAW_TEST_POSIX_HELPER` or `BLUECLAW_TEST_POSIX_HELPER_PATH` is set (`tests/integration/`).
- The admin API (`/admin/api/*`) has no session authentication of its own; it rejects cross-origin mutating requests, and the persona, schedule-tool and learning endpoints require a signed assertion. Keep the listen address on loopback or behind something that authenticates.

## Model-written wording

Model-written wording is the rule that every sentence a person reads from the agent comes from a model.

Replies, approval questions, failure explanations and recovery direction go through the model. Deterministic code validates, normalizes, enforces schemas, orchestrates retries and records diagnostics, and it may hand the model safe facts (failure stage, error code, attempted actions), but it does not compose sentences for people. When a failure needs a judgment, the runtime asks for structured output first and feeds that decision into the reply.

A real task failure always produces a reply. The failure notice is tried in order: written by the task's model, possibly rewritten by a review step, written by the local or device model, and last a raw error with secrets redacted, compacted to 600 characters (bluecollar's `agentcontract/failure_notice.go`). Replies are suppressed only for duplicates, cancelled output and messages from the bot itself.

# Operations

## Runtime configuration

The runtime configuration is the JSON file passed as `--runtime`, and it holds every setting except the people.

| Block | Holds |
|---|---|
| `baseURL` | the address the daemon listens on and advertises |
| `languageModel` | model tiers, embedding model, tier bounds, context window; see [Language models](#language-models) |
| `database` | `driver`, `connectionString`, `migrationDirectoryPath`, `maxOpenConnections` |
| `memory` | `embeddingModel`, `embeddingDimensions`, `embeddingExecutionMode`, `extractionDisabled`, `adminAssertionKeyPath` |
| `agent` | `intake`, `failureRecovery`, `harness` |
| `agentProfiles` | named profiles with `allowedToolNames` |
| `capabilities` | the capability service; see [Capabilities](#capabilities) |
| `connectors` | `chatd` |
| `terminal` | the execution settings in [What is not enforced](#what-is-not-enforced) |
| `scheduler` | `retentionCheckIntervalMinute`, `taskSchedulePollIntervalSecond` |
| `logging` | `directoryPath`, `retentionDays` |

`agent.harness` takes `name`, `agentCommandPath`, `agentArguments` and `toolCatalogURL`.

`config/runtime.standalone.example.json` is a single-process shape and `config/runtime.example.json` a capability-service shape.

## Language models

The language model configuration says where each effort tier reaches a model; blueclaw decides nothing about which model that is.

There are six tiers, `xlow`, `low`, `medium`, `high`, `xhigh` and `max`, and `maximumModelTier` and `minimumModelTier` bound where the runtime may move a task. Two shapes exist, and a configuration that names both is refused (`internal/llm/provider_factory.go`):

- `tiers` maps each tier to an ordered list of endpoints. Each entry has `endpoint`, `model`, and optionally one key source, `apiKeyEnvironment` (the name of an environment variable) or `apiKeyPath` (a file), then `fallbackModels`, `reasoningEffort`, `providerOrder` and `providerSort`. The `Authorization` header is sent only when a key source is named. Entries are tried in order, so a deployment writes its own fallbacks. `fallbackModels` go to the endpoint in the same request, as OpenRouter's `models`, which serves the first it can. An entry with another below it hands a rate limit or an outage straight to the next one; only the last waits and retries. A tier with no entry is an error.
- `capability` names a model per tier (`xlowModel` … `maxModel`), a `decisionModel` for intake, and an `executionMode`, and hands model choice, local runtimes and fallback to the capability service. No key appears in the file.

`embedding` and `decision` are single entries of the same shape. Each is reached at its endpoint when it names one, and through the capability service otherwise. `decision` speaks the decisions API that Jev and Kev serve.

`wordsOnly` is a single entry too, and optional: an OpenAI-compatible endpoint for a small model of your own. When an endpoint refuses a member for their own usage limit (HTTP 402 with `{"error":"usage_limit"}`) before a run has started, blueclaw asks that model whether a written reply alone would finish the message, and if so for the reply (`internal/wordsonly`). It is given no tools and no memory. The message goes out marked with the limit it was answered under, and the run is still recorded as failed. A message that takes more than words, comes with a file, answers a question or continues earlier work gets the ordinary limit notice, and so does every message while the model is out of reach.

Any string in the runtime file may contain `${NAME}`, filled in from the environment at load time; an unset or empty variable is refused by name. A `$` without braces is left as written.

Every structured call leaves as a single function tool with `tool_choice` forcing it, and the runtime reads the call's arguments; it never sends `response_format`. Some local servers treat a forced choice as a hint, so a small model may answer in prose and fail the turn.

## Database

The database is one Postgres instance holding the task store, the ledger, connector queues, schedules and memory.

Migrations are the numbered files in `migrations/`, embedded in the binary and applied in order at boot, forward only. A schema change is a new file; never edit an applied one.

With `database.maxOpenConnections` unset or 0, the daemon asks Postgres for `max_connections` minus `superuser_reserved_connections` and fails if that is below 1. Idle connections match the open limit, idle time is 10 minutes and a connection's lifetime 30 minutes. Health reports pool exhaustion (in use, allowed, waiters) when it cannot get a connection.

### Sealed content

`database.contentKey`, at least 32 bytes in base64, keeps what people say unreadable to anyone who holds the database without the key. Message text, prompts, answers, tool input and results, model exchanges, schedule names and prompts, and error text are stored under AES-256-GCM. `internal/store/sealing` holds the cipher, and a repository marks a value as content by its type, `sealing.Text` or `sealing.Document`. Reading needs no mark.

Without the key everything is stored as written, which suits a database on the company's own disk. A database started without the key keeps its old rows readable after the key is set.

Identifiers, times, states, tool names, and the names and addresses of people stay readable, because queries sort and join on them. `internal/store/postgres/testdata/columns-kept-readable.txt` lists each such column, and a test fails when a column appears that is neither sealed nor listed. A reply's outbox ID ends in eight bytes of an unkeyed digest over the reply, so a holder of the database can check a guess at a reply's exact words.

Losing the key loses the content.

### A login on every query

`database.loginPath` names a file holding a signed token, the login the company's computer already signs in to the record with. Each query then runs in a transaction that sets `agent_store.login` to that token and to nothing afterwards, so a database can hold several companies, decide by row level security whose rows a query reaches, and let connections pass from one company to another. The file is read for every transaction: replacing it is how a login is renewed. A missing or malformed token stops the query before it is sent.

The daemon does not check the token. The database does, against the logins it has accepted. Behind a transaction pooler the connection string also needs `default_query_exec_mode=cache_describe`, because a prepared statement belongs to one server connection.

A query outside a transaction costs two more round trips, one to begin and one to commit.

## HTTP surface

The HTTP surface is every route the daemon serves, defined in `internal/httpserver/router.go`.

| Prefix | For |
|---|---|
| `/admin/api/*` | operators: health, policy and people, runs, approvals, forgetting a tool's results, harness, skills, tools, learning, memory facts, schedules, workspace files, persona, backup, quiesce |
| `/tasks/api/*` | one person's own runs (list, detail, cancel, SSE events), addressed by a `taskSessionID` from a magic link |
| `/agent/api/replies` | reply polling for the `api` connector |
| `/connectors/<platform>/events` | connector ingress (absent under `--inbound acp`) |
| `/harness/tool-catalog` | the per-turn MCP catalog for external harnesses |
| `/debug/pprof/` | Go profiling |
| `/admin`, `/tasks`, `/login`, `/_app` | the Svelte console, built from `admin/` into `web/admin` |

`GET /admin/api/health` reports `status`, `languageModel`, `database` (with the connection pool), `connector`, `backlog`, `protocolIdentity` and `failureReasons`. `protocolIdentity` fails when the Go types and the generated JSON Schemas in `protocol/` have drifted, or when the capability service reports a different protocol; an unconfigured service reports `not_configured` and passes.

## Deployment

A deployment is the daemon, Postgres, the setuid helper and, optionally, a capability service and `chatd` beside it.

`cmd/blueclaw` runs as an ordinary process on the host.

| Binary | Purpose |
|---|---|
| `cmd/blueclaw` | the daemon |
| `cmd/blueclaw-posix-helper` | setuid identity switch, POSIX state sync, filesystem operations |
| `cmd/blueclaw-cli` | terminal client and enrollment |
| `cmd/blueclaw-backup`, `cmd/blueclaw-restore` | workspace and database snapshot bundles |
| `cmd/blueclaw-lab` | virtual session scenario runner |

### Which revision is running

`blueclaw --version` prints it and `GET /admin/api/harness` carries it. The value comes from `-ldflags`, because blueclaw is often built as a submodule whose `.git` points outside the tree:

```bash
go build -ldflags "-X github.com/yeomyeonggeori/blueclaw/internal/buildrevision.injected=$(git rev-parse HEAD)" ./cmd/blueclaw
```

A build without it reports `unknown`, and a deploy check should refuse that.

### Restarting safely

A running process keeps the configuration it started with. Before replacing the binary, call `POST /admin/api/quiesce` to stop taking new work; runs still in flight are interrupted at the next boot and resumed once. `/admin/api/backup/prepare` and `/complete` bracket a snapshot.

## Development

Development means building and testing the Go daemon and the three TypeScript packages.

```bash
go build ./...
go vet ./...
go test ./...
bun install
bun run test
```

`protocol`, `chatd` and `admin` are one Bun workspace. `bun run test` at the root typechecks and runs each package in its own process; do not run bare `bun test` at the root. CI runs these commands with Postgres 16 as a service. After changing a contract in `protocol/src`, run `bun run generate` there; `bun run generate:check` rejects stale artifacts. Zod is the canonical contract, and Go types validate against the generated schemas. A breaking contract change bumps the protocol version. The package defines the shape of a capability descriptor and no tools; a product offers its own catalog to the scenarios through `BLUECLAW_SCENARIO_CAPABILITY_CATALOG`.

| Tier | Gate |
|---|---|
| Unit | none |
| Postgres-backed | `BLUECLAW_TEST_POSTGRES_URL` |
| Worker build | `tools/test-worker-build`, which needs Node and runs the Postgres tier when its gate is set |
| Live model (costs money) | `-tags llmeval` |
| External agent | `BLUECLAW_TEST_CLAUDE_CODE_PATH`, `BLUECLAW_TEST_CODEX_PATH`, `BLUECLAW_TEST_ANTIGRAVITY_PATH`, `BLUECLAW_TEST_ACP_AGENT_PATH` |
| POSIX separation | `BLUECLAW_TEST_POSIX_HELPER`, `BLUECLAW_TEST_POSIX_HELPER_PATH` (root and an installed helper) |
| Virtual session | `--live-llm` or `BLUECLAW_E2E_LIVE=1` |

A virtual session drives the agent loop with no VM and writes every request, response, tool call and artifact to a directory:

```bash
go run ./cmd/blueclaw-lab virtual-session --scenario presentation \
  --artifact-dir .artifacts/blueclaw-e2e --live-llm --decision-model '~typesafe/jev-latest'
```

A live session asks the decision model the runtime asks, so intake and the completion check run as they do on a device. `--decision-model` (or `BLUECLAW_DECISION_MODEL`) is required with `--live-llm`; `--decision-endpoint` (or `BLUECLAW_DECISION_ENDPOINT`) defaults to OpenRouter's decisions API.

Scenarios are defined in `internal/defaultharness/e2e/scenarios.go`; `--scenario-file` loads one from JSON.

### Live model evaluations

Every test that calls a paid model is a `*_llmeval_test.go` file and builds only with the `llmeval` tag: the scenarios in `internal/defaultharness/e2e` with `-tags "appliance llmeval"`, and the memory extraction check and embedding benchmark in `tests/integration` with `-tags llmeval`. Building with the tag is the request to run them and accepts the cost, so no variable beside it switches them on, and a missing input fails the test and names the variable. Choose one with `-run`. Without the tag, `go test ./...` does not build them.

The scenarios drive a product's tools and skills, which this checkout does not carry. From a checkout of internkim, with `.dependency/blueclaw` as the working directory, or from a standalone checkout with `INTERNKIM` pointing at one:

```bash
export INTERNKIM=~/Developer/work/internkim
monkeys run @standalone sh -c '
  BLUECLAW_E2E_LLM_PROVIDER=endpoint \
  BLUECLAW_E2E_LLM_ENDPOINT=$BLUECLAW_MODEL_ENDPOINT \
  BLUECLAW_E2E_LLM_MODEL=$BLUECLAW_MODEL \
  BLUECOLLAR_MODEL_API_KEY=$OPENROUTER_API_KEY \
  BLUECLAW_SCENARIO_CAPABILITY_CATALOG=$INTERNKIM/pkg/capabilityprotocol/generated/capability-tools.json \
  BLUECLAW_SCENARIO_SKILL_ROOTS=$INTERNKIM/.dependency/internkim-plugin/skills \
  go test -tags "appliance llmeval" -run TestFileDeliveryRouteLive -v ./internal/defaultharness/e2e'
```

This checkout declares only `@standalone` in `.monkeys`; it holds the model endpoint, model name, decision endpoint and `OPENROUTER_API_KEY` that the command forwards. `TestGatewayRoutingWiredLive` also reads `BLUECLAW_DECISION_ENDPOINT` and `BLUECLAW_DECISION_MODEL`, both set by `@standalone`.

| Variable | Needed for |
|---|---|
| `BLUECLAW_E2E_LLM_ENDPOINT` or `BLUECLAW_E2E_LLM_UNIX_SOCKET` | the chat model |
| `BLUECLAW_SCENARIO_CAPABILITY_CATALOG` | the product's tool catalog |
| `BLUECLAW_SCENARIO_SKILL_ROOTS` | the product's skill directories |

`requireEvaluationInput` and the other `require*` helpers in `internal/defaultharness/e2e/evaluation_inputs_test.go` are the one place there that decides to fail, and `tests/integration` has its own `requireEvaluationInput`; a new evaluation calls them instead of `t.Skip`.

```bash
monkeys run @standalone sh -c 'BLUECLAW_LIVE_LLM_MODEL=$BLUECLAW_MODEL \
  go test -tags llmeval -run TestMemoryLiveLLMExtractsCorrectsAndRecalls -v ./tests/integration'
```

### Screenshots

The terminal client images in the README are generated by `./tools/shoot-tui-screenshots`, which builds the client, serves a seeded admin API and renders each screen with headless Chrome. Re-shoot them after changing `internal/tui`.

`AGENTS.md` holds the conventions the code follows.

# Q&A

### Can I run Claude Code or Codex inside blueclaw?

Yes. Set `agent.harness.name` to `claude-code`, `codex`, `antigravity` or `acp`, and point `agentCommandPath` at the executable. The agent starts as the requester's POSIX user and reaches blueclaw's tools through an MCP catalog published for that turn. blueclaw refuses to start it unless the POSIX boundary is configured, because the agent brings a shell of its own.

### How is this different from running the agent in a container?

A container isolates the agent from the machine. blueclaw isolates the people using the agent from each other inside one workspace: different Linux users, different `0700` homes, different groups. The two compose, and `terminal.mode` `sandbox` adds bubblewrap where it is available.

### What stops the agent from running a dangerous command?

The requester's own permissions. The command runs as an unprivileged user and the kernel refuses what that user may not do. Calls with effects beyond the machine go to a person at the approval gate before they run.

### Does it need Linux?

No. It is deployed on Linux, and macOS runs the same POSIX separation tests. macOS has no bubblewrap, so `terminal.mode` stays `native` there.

### Do I need a chat platform?

No. The `api` connector accepts a JSON POST and serves replies over HTTP. Postgres is required: the task store and the ledger live there.

### Can a harness call tools in parallel?

The default harness uses native tool calling, and several calls in one model response run as a batch in order, stopping at the first failure. A call whose input depends on an earlier result still costs a round trip; letting the model write code that calls tools would remove that, but only with a new privileged channel from the requester's process into the runtime, which the POSIX model avoids.

### Is there a binary release or a Docker image?

No. Build from source.

### Where do I report a security problem?

Follow [SECURITY.md](https://github.com/yeomyeonggeori/blueclaw/blob/main/SECURITY.md) and do not open a public issue.
