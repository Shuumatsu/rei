const { workspace, window, commands } = require('vscode');
const { LanguageClient, TransportKind } = require('vscode-languageclient/node');
const fs = require('fs');
const path = require('path');

/** @type {LanguageClient | undefined} */
let client;
/** @type {import('vscode').OutputChannel | undefined} */
let outputChannel;

// The build command we point users at when the server binary is missing.
const BUILD_HINT = 'go build -o bin/reilsp ./lsp/cmd/reilsp';

/**
 * Resolve the path to the reilsp server binary.
 *
 * Preference order:
 *   1. The `rei.server.path` setting, if set (absolute, or relative to the
 *      first workspace folder when one is open).
 *   2. The bundled/relative default. In a dev checkout this extension lives in
 *      `editors/vscode/`, so the binary is two levels up in `bin/reilsp`.
 *
 * @returns {string}
 */
function resolveServerPath() {
    const configured = workspace.getConfiguration('rei').get('server.path');
    if (typeof configured === 'string' && configured.trim() !== '') {
        let p = configured.trim();
        if (!path.isAbsolute(p)) {
            const folders = workspace.workspaceFolders;
            const base = folders && folders.length > 0 ? folders[0].uri.fsPath : process.cwd();
            p = path.join(base, p);
        }
        return p;
    }
    // Default: the binary produced by `go build -o bin/reilsp ./lsp/cmd/reilsp`
    // at the repo root. In a dev checkout the unbundled source runs from
    // `editors/vscode/` (binary two levels up), while the esbuild bundle runs
    // from `editors/vscode/dist/` (binary three levels up). Probe both so the
    // default works in either layout; fall back to the source-relative path so
    // the error message reports a sensible location.
    const candidates = [
        path.join(__dirname, '..', '..', 'bin', 'reilsp'),
        path.join(__dirname, '..', '..', '..', 'bin', 'reilsp')
    ];
    for (const candidate of candidates) {
        if (fs.existsSync(candidate)) {
            return candidate;
        }
    }
    return candidates[0];
}

/**
 * Start (or restart) the language client against the resolved server binary.
 * Returns true on success, false if startup was aborted (e.g. missing binary).
 *
 * @returns {Promise<boolean>}
 */
async function startClient() {
    const serverCommand = resolveServerPath();

    if (!fs.existsSync(serverCommand)) {
        const message =
            `Rei LSP server not found at ${serverCommand}; build it with: ${BUILD_HINT} ` +
            `(or set "rei.server.path" to the binary location).`;
        outputChannel && outputChannel.appendLine(message);
        window.showErrorMessage(message);
        return false;
    }

    const serverOptions = {
        run: { command: serverCommand, transport: TransportKind.stdio },
        debug: { command: serverCommand, transport: TransportKind.stdio }
    };

    const clientOptions = {
        // Register the server for `.rei` documents.
        documentSelector: [{ scheme: 'file', language: 'rei' }],
        outputChannel: outputChannel
    };

    client = new LanguageClient(
        'reiLanguageServer',
        'Rei Language Server',
        serverOptions,
        clientOptions
    );

    try {
        await client.start();
        outputChannel && outputChannel.appendLine(`Rei language server started: ${serverCommand}`);
        return true;
    } catch (err) {
        const detail = err instanceof Error ? err.message : String(err);
        const message =
            `Failed to start the Rei language server (${serverCommand}): ${detail}. ` +
            `Verify the binary is built and executable: ${BUILD_HINT}`;
        outputChannel && outputChannel.appendLine(message);
        window.showErrorMessage(message);
        client = undefined;
        return false;
    }
}

/** Stop the running client, if any, ignoring errors from an unstarted client. */
async function stopClient() {
    if (!client) {
        return;
    }
    const current = client;
    client = undefined;
    try {
        await current.stop();
    } catch (err) {
        const detail = err instanceof Error ? err.message : String(err);
        outputChannel && outputChannel.appendLine(`Error stopping Rei language server: ${detail}`);
    }
}

/**
 * @param {import('vscode').ExtensionContext} context
 */
async function activate(context) {
    outputChannel = window.createOutputChannel('Rei Language Server');
    context.subscriptions.push(outputChannel);

    context.subscriptions.push(
        commands.registerCommand('rei.restartServer', async () => {
            outputChannel && outputChannel.appendLine('Restarting Rei language server...');
            await stopClient();
            await startClient();
        })
    );

    await startClient();
}

function deactivate() {
    return stopClient();
}

module.exports = {
    activate,
    deactivate
};
