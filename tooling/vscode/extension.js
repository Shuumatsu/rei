const { workspace, window, commands } = require('vscode');
const { LanguageClient, TransportKind } = require('vscode-languageclient/node');
const fs = require('fs');
const path = require('path');

let client;
let outputChannel;

const BUILD_HINT = 'go build -o bin/reilsp ./tooling/lsp/cmd/reilsp';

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
