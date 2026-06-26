const { LanguageClient, TransportKind } = require('vscode-languageclient/node');
const path = require('path');

let client;

function activate(context) {
    // Because this extension lives in `editors/vscode/`, the compiled binary
    // is expected to be in `../../bin/reilsp` relative to this extension.
    const serverCommand = path.join(__dirname, '..', '..', 'bin', 'reilsp');

    const serverOptions = {
        run: { command: serverCommand, transport: TransportKind.stdio },
        debug: { command: serverCommand, transport: TransportKind.stdio }
    };

    const clientOptions = {
        // Register the server for `.rei` documents
        documentSelector: [{ scheme: 'file', language: 'rei' }],
    };

    client = new LanguageClient(
        'reiLanguageServer',
        'Rei Language Server',
        serverOptions,
        clientOptions
    );

    client.start();
}

function deactivate() {
    if (!client) {
        return undefined;
    }
    return client.stop();
}

module.exports = {
    activate,
    deactivate
};
