const { spawn } = require('node:child_process');
const { constants } = require('node:os');
const { connect } = require('node:net');
const { once } = require('node:events');
const { Readable, Writable } = require('node:stream');

async function exitCodeOf(child) {
	const [code, signal] = await once(child, 'exit');
	return code ?? 128 + constants.signals[signal];
}

let answering;

return {
	serve(handler) {
		answering = handler;
	},
	ask: (request) => answering(request),
	connect(address) {
		const separator = address.lastIndexOf(':');
		const socket = connect({ host: address.slice(0, separator), port: Number(address.slice(separator + 1)) });
		return {
			opened: once(socket, 'connect'),
			readable: Readable.toWeb(socket),
			writable: Writable.toWeb(socket),
			close: async () => socket.destroy()
		};
	},
	async start([path, ...commandArguments], { cwd, env, stdin }) {
		const child = spawn(path, commandArguments, {
			cwd,
			env,
			detached: true,
			stdio: [stdin === 'pipe' ? 'pipe' : 'ignore', 'pipe', 'pipe']
		});
		const exitCode = exitCodeOf(child);
		exitCode.catch(() => {});
		await once(child, 'spawn');
		return {
			pid: child.pid,
			stdin: child.stdin ? Writable.toWeb(child.stdin) : null,
			stdout: Readable.toWeb(child.stdout),
			stderr: Readable.toWeb(child.stderr),
			exitCode,
			kill: (signal) => child.kill(signal)
		};
	}
};
