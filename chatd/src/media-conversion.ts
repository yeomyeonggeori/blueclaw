export class MediaNotConverted extends Error {
	constructor(contentType: string, reason: string) {
		super(`the company host could not convert this ${contentType} file into one the messenger keeps: ${reason}`);
		this.name = "MediaNotConverted";
	}
}

const conversionTimeoutMilliseconds = 10 * 60 * 1000;

export function runFfmpeg(conversionArguments: string[], contentType: string): Promise<void> {
	return run(["ffmpeg", "-y", "-nostdin", "-loglevel", "error", "-protocol_whitelist", "file,pipe", ...conversionArguments], contentType);
}

export async function run(command: string[], contentType: string): Promise<void> {
	const child = start(command, contentType);
	const [exitCode, errorOutput] = await Promise.all([child.exited, new Response(child.stderr).text()]);
	if (exitCode === 0) return;
	const lastLine = errorOutput.trim().split("\n").at(-1) ?? "";
	throw new MediaNotConverted(contentType, lastLine || `${command[0]} exited with ${exitCode}`);
}

function start(command: string[], contentType: string) {
	try {
		return Bun.spawn(command, {
			stdin: "ignore",
			stdout: "ignore",
			stderr: "pipe",
			timeout: conversionTimeoutMilliseconds,
		});
	} catch (error) {
		throw new MediaNotConverted(contentType, `${command[0]} could not be started (${String(error)}); install ${command[0]} on the company host`);
	}
}
