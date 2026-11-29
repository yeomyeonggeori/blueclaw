import { createConnection } from "node:net";

export type KeepFilesWritten = () => Promise<void>;

const barrierRequest = "wait\n";
const answersThatKeep = new Set(["kept", "unjournaled"]);

export function askingTheFileJournalAt(socketPath: string): KeepFilesWritten {
	return () =>
		new Promise<void>((resolve, reject) => {
			let answer = "";
			const connection = createConnection(socketPath);
			connection.setEncoding("utf8");
			connection.on("connect", () => connection.write(barrierRequest));
			connection.on("data", (chunk: string) => {
				answer += chunk;
				if (answer.includes("\n")) connection.end();
			});
			connection.on("error", (failure) =>
				reject(new Error(`asking the file journal at ${socketPath} to keep what was written: ${failure.message}`)),
			);
			connection.on("close", () => {
				const said = answer.trim();
				if (answersThatKeep.has(said)) return resolve();
				reject(new Error(`the file journal at ${socketPath} did not keep what was written: ${said || "it closed without an answer"}`));
			});
		});
}
