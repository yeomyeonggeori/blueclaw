import { afterEach, describe, expect, test } from "bun:test";
import { mkdtempSync, rmSync } from "node:fs";
import { createServer, type Server } from "node:net";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { holdTheAgentUntilItsFilesAreKept, heldUntilTheAgentsFilesAreKept } from "../src/adapters/buzz/agent-files-kept.ts";
import { askingTheFileJournalAt } from "../src/adapters/buzz/file-journal.ts";
import { createBuzzRelayClient } from "../src/adapters/buzz/relay-client.ts";
import type { RelayConnection } from "../src/adapters/buzz/relay-connection.ts";
import { pubkeyFromSecret } from "../src/adapters/buzz/user-session.ts";
import type { BuzzEvent } from "../src/adapters/buzz/types.ts";

const agentSecretHex = "1".repeat(64);
const personSecretHex = "2".repeat(64);
const streamMessageKind = 9;
const typingIndicatorKind = 20002;

type Journal = { socketPath: string; asked: string[]; server: Server; directory: string };

const opened: Journal[] = [];
let releaseTheAgent = () => {};

afterEach(() => {
	releaseTheAgent();
	for (const journal of opened.splice(0)) {
		journal.server.close();
		rmSync(journal.directory, { recursive: true, force: true });
	}
});

async function aJournalAnswering(answer: () => Promise<string>): Promise<Journal> {
	const directory = mkdtempSync(join(tmpdir(), "journal-"));
	const socketPath = join(directory, "barrier.sock");
	const asked: string[] = [];
	const server = createServer((connection) => {
		connection.setEncoding("utf8");
		connection.on("data", async (request: string) => {
			asked.push(request);
			connection.end(`${await answer()}\n`);
		});
	});
	await new Promise<void>((resolve) => server.listen(socketPath, resolve));
	const journal = { socketPath, asked, server, directory };
	opened.push(journal);
	return journal;
}

function aRelayRecording(secretHex: string, published: string[]): RelayConnection {
	const event = (kind: number): BuzzEvent => ({ id: `event-${kind}`, pubkey: "", created_at: 0, kind, tags: [], content: "", sig: "" });
	return heldUntilTheAgentsFilesAreKept({
		pubkeyHex: pubkeyFromSecret(secretHex),
		connect: async () => {},
		connectUnlessRestricted: async () => {},
		disconnect: () => {},
		subscribe: () => {},
		query: async () => [],
		queryComplete: async () => ({ events: [], complete: true }),
		publish: async (kind) => {
			published.push(`published ${kind}`);
			return event(kind);
		},
		publishForAcknowledgement: async (kind) => {
			published.push(`published ${kind}`);
			return "";
		},
	});
}

function holdTheAgentOn(journal: Journal): void {
	releaseTheAgent = holdTheAgentUntilItsFilesAreKept(pubkeyFromSecret(agentSecretHex), askingTheFileJournalAt(journal.socketPath));
}

describe("a message the agent sends", () => {
	test("leaves only once the file journal has kept what was written before it", async () => {
		const happened: string[] = [];
		const journal = await aJournalAnswering(async () => {
			await Bun.sleep(50);
			happened.push("kept");
			return "kept";
		});
		holdTheAgentOn(journal);

		await aRelayRecording(agentSecretHex, happened).publish(streamMessageKind, "done", []);

		expect(journal.asked).toEqual(["wait\n"]);
		expect(happened).toEqual(["kept", `published ${streamMessageKind}`]);
	});

	test("leaves at once from a host that journals nothing", async () => {
		const published: string[] = [];
		holdTheAgentOn(await aJournalAnswering(async () => "unjournaled"));

		await aRelayRecording(agentSecretHex, published).publishForAcknowledgement(streamMessageKind, "done", []);

		expect(published).toEqual([`published ${streamMessageKind}`]);
	});

	test("is not sent when the file journal could not keep the files", async () => {
		const published: string[] = [];
		holdTheAgentOn(await aJournalAnswering(async () => "failed: the company's files were not kept off the box in time"));

		await expect(aRelayRecording(agentSecretHex, published).publish(streamMessageKind, "done", [])).rejects.toThrow(
			"did not keep what was written: failed: the company's files were not kept off the box in time",
		);
		expect(published).toEqual([]);
	});

	test("is not sent when nothing answers at the file journal's socket", async () => {
		const published: string[] = [];
		const directory = mkdtempSync(join(tmpdir(), "journal-"));
		releaseTheAgent = holdTheAgentUntilItsFilesAreKept(pubkeyFromSecret(agentSecretHex), askingTheFileJournalAt(join(directory, "barrier.sock")));

		await expect(aRelayRecording(agentSecretHex, published).publish(streamMessageKind, "done", [])).rejects.toThrow(
			"asking the file journal at",
		);
		expect(published).toEqual([]);
		rmSync(directory, { recursive: true, force: true });
	});

	test("is held on every relay connection made with the agent's key, the pooled ones included", async () => {
		holdTheAgentOn(await aJournalAnswering(async () => "failed: the bucket is unreachable"));

		const relay = createBuzzRelayClient("ws://127.0.0.1:9", agentSecretHex);

		await expect(relay.publish(streamMessageKind, "done", [])).rejects.toThrow("the bucket is unreachable");
	});

	test("that only says it is typing is not held, since no relay keeps it", async () => {
		const published: string[] = [];
		const journal = await aJournalAnswering(async () => "failed: the bucket is unreachable");
		holdTheAgentOn(journal);

		await aRelayRecording(agentSecretHex, published).publish(typingIndicatorKind, "", []);

		expect(journal.asked).toEqual([]);
		expect(published).toEqual([`published ${typingIndicatorKind}`]);
	});
});

test("a person's own message does not wait on the agent's file journal", async () => {
	const published: string[] = [];
	const journal = await aJournalAnswering(async () => "failed: the bucket is unreachable");
	holdTheAgentOn(journal);

	await aRelayRecording(personSecretHex, published).publish(streamMessageKind, "hello", []);

	expect(journal.asked).toEqual([]);
	expect(published).toEqual([`published ${streamMessageKind}`]);
});
