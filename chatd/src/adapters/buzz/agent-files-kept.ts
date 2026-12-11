import type { KeepFilesWritten } from "./file-journal.ts";
import type { RelayConnection } from "./relay-connection.ts";

type TheAgent = { pubkeyHex: string; keepFilesWritten: KeepFilesWritten };

let theAgent: TheAgent | undefined;

export function holdTheAgentUntilItsFilesAreKept(pubkeyHex: string, keepFilesWritten: KeepFilesWritten): () => void {
	const held = { pubkeyHex, keepFilesWritten };
	theAgent = held;
	return () => {
		if (theAgent === held) theAgent = undefined;
	};
}

export function heldUntilTheAgentsFilesAreKept(connection: RelayConnection): RelayConnection {
	return {
		...connection,
		publish: async (kind, content, tags, createdAtSeconds) => {
			await keepTheAgentsFilesBefore(connection.pubkeyHex, kind);
			return connection.publish(kind, content, tags, createdAtSeconds);
		},
		publishForAcknowledgement: async (kind, content, tags) => {
			await keepTheAgentsFilesBefore(connection.pubkeyHex, kind);
			return connection.publishForAcknowledgement(kind, content, tags);
		},
	};
}

// NIP-01: a relay is not expected to store an event of a kind from 20000 to 29999.
function isEphemeral(kind: number): boolean {
	return kind >= 20_000 && kind < 30_000;
}

async function keepTheAgentsFilesBefore(pubkeyHex: string, kind: number): Promise<void> {
	const agent = theAgent;
	if (!agent || agent.pubkeyHex !== pubkeyHex || isEphemeral(kind)) return;
	const startedAt = performance.now();
	try {
		await agent.keepFilesWritten();
	} catch (failure) {
		console.error(`[file-journal] the agent's kind ${kind} event is not sent: ${failure instanceof Error ? failure.message : failure}`);
		throw failure;
	}
	console.log(`[file-journal] the files written before the agent's kind ${kind} event were kept in ${Math.round(performance.now() - startedAt)}ms`);
}
