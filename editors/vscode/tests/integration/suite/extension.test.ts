import * as assert from 'assert';
import * as cp from 'child_process';
import * as fs from 'fs';
import { createRequire } from 'module';
import * as os from 'os';
import * as path from 'path';
import * as vscode from 'vscode';

function fixtureUri(name: string): vscode.Uri {
    const folder = vscode.workspace.workspaceFolders?.[0];
    assert.ok(folder, 'fixture workspace folder is open');
    return vscode.Uri.joinPath(folder.uri, name);
}

function errorDiagnostics(uri: vscode.Uri): vscode.Diagnostic[] {
    return vscode.languages
        .getDiagnostics(uri)
        .filter((d) => d.severity === vscode.DiagnosticSeverity.Error);
}

async function pollUntil<T>(
    fn: () => T | undefined,
    timeoutMs: number,
    intervalMs = 250
): Promise<T | undefined> {
    const deadline = Date.now() + timeoutMs;
    for (;;) {
        const value = fn();
        if (value !== undefined) {
            return value;
        }
        if (Date.now() > deadline) {
            return undefined;
        }
        await new Promise((resolve) => setTimeout(resolve, intervalMs));
    }
}

suite('YAMMM extension integration', () => {
    test('extension activates', async () => {
        const ext = vscode.extensions.getExtension('simon-lentz.yammm');
        assert.ok(ext, 'extension simon-lentz.yammm is installed in the dev host');
        await ext.activate();
        assert.ok(ext.isActive, 'extension reports active');
    });

    // Diagnostics arrive only if the client started, the server analyzed the document, and its publication
    // came back over the protocol.
    test('language server publishes diagnostics for a broken schema', async () => {
        const uri = fixtureUri('broken.yammm');
        const doc = await vscode.workspace.openTextDocument(uri);
        await vscode.window.showTextDocument(doc);

        const errors = await pollUntil(() => {
            const diags = errorDiagnostics(uri);
            return diags.length > 0 ? diags : undefined;
        }, 30_000);

        assert.ok(
            errors !== undefined && errors.length > 0,
            'expected at least one error diagnostic for broken.yammm (E_NO_PRIMARY_KEY)'
        );
    });

    test('valid schema stays free of error diagnostics', async () => {
        const uri = fixtureUri('valid.yammm');
        const doc = await vscode.workspace.openTextDocument(uri);
        await vscode.window.showTextDocument(doc);

        // The pipeline is proven live by the broken-schema test; a short
        // settle window guards against late-arriving false positives here.
        await new Promise((resolve) => setTimeout(resolve, 2_000));
        const errors = errorDiagnostics(uri);
        assert.strictEqual(
            errors.length,
            0,
            `expected no error diagnostics for valid.yammm, got: ${errors
                .map((d) => d.message)
                .join('; ')}`
        );
    });

    test('language server provides hover for a type declaration', async () => {
        const uri = fixtureUri('valid.yammm');
        const doc = await vscode.workspace.openTextDocument(uri);
        await vscode.window.showTextDocument(doc);

        // Line 2, character 7 is the "P" of "type Person {". Poll because
        // the server may still be analyzing when the document first opens.
        const position = new vscode.Position(2, 7);
        const deadline = Date.now() + 30_000;
        let hovers: vscode.Hover[] = [];
        for (;;) {
            hovers = await vscode.commands.executeCommand<vscode.Hover[]>(
                'vscode.executeHoverProvider',
                uri,
                position
            );
            if (hovers.length > 0 || Date.now() > deadline) {
                break;
            }
            await new Promise((resolve) => setTimeout(resolve, 250));
        }

        assert.ok(
            hovers.length > 0,
            'expected a hover result for the Person type declaration'
        );
        const text = hovers
            .flatMap((h) => h.contents)
            .map((c) => (typeof c === 'string' ? c : c.value))
            .join('\n');
        assert.ok(
            text.includes('Person'),
            `hover content should mention the type name, got: ${text}`
        );
    });
});

type Level = 'trace' | 'debug' | 'info' | 'warn' | 'error';

interface Extension {
    activate(context: unknown): void;
    deactivate(): Thenable<void> | undefined;
}

function platformDir(): string {
    const arm = os.arch() === 'arm64';
    switch (os.platform()) {
        case 'darwin':
            return arm ? 'darwin-arm64' : 'darwin-amd64';
        case 'win32':
            return arm ? 'windows-arm64' : 'windows-amd64';
        default:
            return arm ? 'linux-arm64' : 'linux-amd64';
    }
}

// Instance is a fresh copy of the bundled extension. The test answers its prompts, fires its configuration
// changes, reads its messages, output, file watchers and server processes, and can have the system refuse
// every signal sent to a server.
class Instance {
    readonly extension: Extension;
    readonly pending: ((item: string | undefined) => void)[] = [];
    shown = 0;
    readonly errors: string[] = [];
    readonly lines: { level: Level; text: string }[] = [];
    readonly watchers: { disposed: boolean }[] = [];
    readonly servers: cp.ChildProcess[] = [];
    refuseKill = false;
    readonly root = fs.mkdtempSync(path.join(os.tmpdir(), 'yammm-extension-'));
    readonly subscriptions: vscode.Disposable[] = [];
    private readonly configuration = new vscode.EventEmitter<vscode.ConfigurationChangeEvent>();

    constructor(overrides: Record<string, unknown> = {}) {
        const record = (level: Level) => (text: string | Error) => {
            this.lines.push({ level, text: String(text) });
        };
        const channel: vscode.LogOutputChannel = {
            name: 'YAMMM',
            logLevel: vscode.LogLevel.Info,
            onDidChangeLogLevel: new vscode.EventEmitter<vscode.LogLevel>().event,
            trace: record('trace'),
            debug: record('debug'),
            info: record('info'),
            warn: record('warn'),
            error: record('error'),
            append: () => undefined,
            appendLine: () => undefined,
            replace: () => undefined,
            clear: () => undefined,
            show: () => undefined,
            hide: () => undefined,
            dispose: () => undefined,
        };
        const never = new vscode.EventEmitter<vscode.Uri>().event;
        const window = Object.create(vscode.window, {
            createOutputChannel: { value: () => channel },
            showInformationMessage: {
                value: () => {
                    this.shown++;
                    return new Promise<string | undefined>((answer) => this.pending.push(answer));
                },
            },
            showErrorMessage: {
                value: (message: string) => {
                    this.errors.push(message);
                    return Promise.resolve(undefined);
                },
            },
        });
        const workspace = Object.create(vscode.workspace, {
            createFileSystemWatcher: {
                value: (): vscode.FileSystemWatcher => {
                    const watcher = { disposed: false };
                    this.watchers.push(watcher);
                    return {
                        ignoreCreateEvents: false,
                        ignoreChangeEvents: false,
                        ignoreDeleteEvents: false,
                        onDidCreate: never,
                        onDidChange: never,
                        onDidDelete: never,
                        dispose: () => {
                            watcher.disposed = true;
                        },
                    };
                },
            },
            onDidChangeConfiguration: { value: this.configuration.event },
        });
        const api = { ...vscode, window, workspace };
        const childProcess = {
            ...cp,
            spawn: (command: string, args: readonly string[], options: cp.SpawnOptions) => {
                const child = cp.spawn(command, args, options);
                this.servers.push(child);
                // ChildProcess.kill reports a refused signal as an 'error' event when its handle returns an errno.
                const handle = (child as unknown as { _handle: { kill(signal: number): number } | null })._handle;
                if (handle) {
                    const kill = handle.kill.bind(handle);
                    handle.kill = (signal) => (this.refuseKill ? -os.constants.errno.EPERM : kill(signal));
                }
                return child;
            },
        };
        const load = createRequire(__filename);
        const bundle = path.resolve(__dirname, '..', '..', 'out', 'extension.js');
        const module = { exports: {} };
        const resolve = (id: string): unknown =>
            id in overrides ? overrides[id] : id === 'vscode' ? api : id === 'child_process' ? childProcess : load(id);
        new Function('require', 'module', 'exports', '__filename', '__dirname', fs.readFileSync(bundle, 'utf8'))(
            resolve,
            module,
            module.exports,
            bundle,
            path.dirname(bundle)
        );
        this.extension = module.exports as Extension;
    }

    activate(): void {
        this.extension.activate({
            subscriptions: this.subscriptions,
            asAbsolutePath: (p: string) => path.join(this.root, p),
        });
    }

    // writeServer puts a script where the extension looks for its bundled binary.
    writeServer(script: string): void {
        const dir = path.join(this.root, 'bin', platformDir());
        fs.mkdirSync(dir, { recursive: true });
        fs.writeFileSync(path.join(dir, 'yammm'), script, { mode: 0o755 });
    }

    fire(section: string): void {
        this.configuration.fire({
            affectsConfiguration: (s: string) => section === s || section.startsWith(s + '.'),
        });
    }

    answer(item: string | undefined): void {
        for (const answer of this.pending.splice(0)) {
            answer(item);
        }
    }

    started(): number {
        return this.lines.filter((l) => l.text === 'YAMMM Language Server started').length;
    }

    live(): number {
        return this.servers.filter((s) => s.exitCode === null && s.signalCode === null).length;
    }

    async awaitStarted(n: number): Promise<void> {
        const ok = await pollUntil(() => (this.started() >= n ? true : undefined), 30_000);
        assert.ok(ok, `the server started ${this.started()} times, want ${n}`);
    }

    async close(): Promise<void> {
        await this.extension.deactivate();
        for (const d of this.subscriptions.splice(0)) {
            d.dispose();
        }
        await pollUntil(() => (this.live() === 0 ? true : undefined), 10_000);
    }

    kill(): void {
        this.refuseKill = false;
        for (const d of this.subscriptions.splice(0)) {
            d.dispose();
        }
        for (const s of this.servers) {
            s.kill();
        }
        fs.rmSync(this.root, { recursive: true, force: true });
    }
}

async function withoutPath<T>(fn: () => Promise<T>): Promise<T> {
    const saved = process.env.PATH;
    process.env.PATH = '';
    try {
        return await fn();
    } finally {
        process.env.PATH = saved;
    }
}

const tick = () => new Promise((resolve) => setImmediate(resolve));

// writeClosingServer writes a server that runs yammm until it removes the returned file, then ends yammm and
// stays alive. yammm reads standard input through descriptor 3, since dash gives a background command /dev/null.
function writeClosingServer(ext: Instance, yammm: string): string {
    const close = path.join(ext.root, 'close');
    ext.writeServer(
        `#!/bin/sh\nexec 3<&0\n'${yammm}' "$@" <&3 3<&- &\nexec >&-\n` +
            `while ! rm '${close}' 2>/dev/null; do sleep 0.1; done\nkill $!\nexec sleep 30\n`
    );
    return close;
}

suite('YAMMM extension server lifecycle', () => {
    let instances: Instance[] = [];
    const instance = () => {
        const i = new Instance();
        instances.push(i);
        return i;
    };
    teardown(() => {
        for (const i of instances) {
            i.kill();
        }
        instances = [];
    });

    test('a start that failed leaves nothing to stop', async () => {
        const ext = instance();
        ext.writeServer('#!/bin/sh\nexit 3\n');
        ext.activate();
        const failed = await pollUntil(
            () => ext.errors.find((e) => e.startsWith('YAMMM: Failed to start language server')),
            30_000
        );
        assert.ok(failed, `the start did not fail: ${ext.errors.join('; ')}`);
        await ext.extension.deactivate();
        assert.strictEqual(ext.live(), 0);
        const stopped = ext.lines.find((l) => l.text.startsWith('Failed to stop'));
        assert.strictEqual(stopped, undefined, 'a client whose start failed is not stopped');
    });

    test('restarts share the two file watchers, and closing disposes them', async () => {
        const ext = instance();
        ext.activate();
        await ext.awaitStarted(1);
        for (let n = 2; n <= 4; n++) {
            ext.fire('yammm.lsp.logLevel');
            ext.answer('Restart');
            await ext.awaitStarted(n);
        }
        assert.ok(ext.watchers.every((w) => !w.disposed), 'no watcher is disposed while the extension runs');
        await ext.close();
        assert.strictEqual(ext.watchers.length, 2);
        assert.ok(ext.watchers.every((w) => w.disposed), 'every watcher is disposed');
    });

    test('a restart asked for while another runs waits for it', async () => {
        const ext = instance();
        ext.activate();
        await ext.awaitStarted(1);
        ext.fire('yammm.lsp');
        ext.answer('Restart');
        await tick();
        ext.fire('yammm.lsp');
        ext.answer('Restart');
        await ext.awaitStarted(3);
        await ext.close();
        assert.strictEqual(ext.live(), 0, `${ext.live()} of ${ext.servers.length} servers outlived the extension`);
    });

    test('a change while the prompt is open draws no second prompt', async () => {
        const ext = instance();
        ext.activate();
        await ext.awaitStarted(1);
        ext.fire('yammm.lsp.logLevel');
        ext.fire('yammm.lsp.moduleRoot');
        assert.strictEqual(ext.shown, 1);
        ext.answer('Later');
        await ext.close();
    });

    test('a trace setting change draws no restart prompt', async () => {
        const ext = instance();
        ext.activate();
        await ext.awaitStarted(1);
        ext.fire('yammm.trace.server');
        assert.strictEqual(ext.shown, 0);
        await ext.close();
    });

    test("the server's log lines keep their levels", async () => {
        const ext = instance();
        ext.activate();
        await ext.awaitStarted(1);
        const line = await pollUntil(
            () => ext.lines.find((l) => l.text.includes('"msg":"yammm lsp started"')),
            10_000
        );
        assert.ok(line, 'the server logged its start');
        assert.strictEqual(line.level, 'info');
        await ext.close();
    });

    test('a missing binary still takes a configuration change', async () => {
        const ext = instance();
        await withoutPath(async () => {
            ext.activate();
            const missing = await pollUntil(
                () => ext.errors.find((e) => e.includes('Could not find the yammm binary')),
                10_000
            );
            assert.ok(missing, 'the missing binary is reported');
            ext.fire('yammm.lsp.serverPath');
        });
        assert.strictEqual(ext.shown, 1);
        ext.answer('Restart');
        await ext.awaitStarted(1);
        await ext.close();
    });

    test('a restart that finds no binary says so', async () => {
        const ext = instance();
        ext.activate();
        await ext.awaitStarted(1);
        await withoutPath(async () => {
            ext.fire('yammm.lsp');
            ext.answer('Restart');
            const missing = await pollUntil(
                () => ext.errors.find((e) => e.includes('Could not find the yammm binary')),
                10_000
            );
            assert.ok(missing, 'the missing binary is reported');
        });
        await ext.close();
        assert.strictEqual(ext.live(), 0);
    });

    test("each line keeps its slog record's level, and any other line is an error", async () => {
        const ext = instance();
        const records = ['ERROR', 'WARN', 'INFO', 'DEBUG', 'DEBUG-4', 'WARN+2'];
        ext.writeServer(
            '#!/bin/sh\n' +
                records.map((l) => `echo '{"level":"${l}","msg":"m ${l}"}' >&2\n`).join('') +
                "echo 'panic: no record' >&2\nexit 3\n"
        );
        ext.activate();
        const want = new Map<string, Level>([
            ['m ERROR', 'error'],
            ['m WARN', 'warn'],
            ['m INFO', 'info'],
            ['m DEBUG', 'debug'],
            ['m DEBUG-4', 'trace'],
            ['m WARN+2', 'warn'],
            ['panic: no record', 'error'],
        ]);
        const levelOf = (text: string) => ext.lines.find((l) => l.text.includes(text))?.level;
        await pollUntil(() => ([...want.keys()].every((t) => levelOf(t) !== undefined) ? true : undefined), 30_000);
        for (const [text, level] of want) {
            assert.strictEqual(levelOf(text), level, text);
        }
    });

    test('a stop while the client restarts a crashed server waits for the restart', async () => {
        const yammm = (process.env.PATH ?? '')
            .split(path.delimiter)
            .map((dir) => path.join(dir, 'yammm'))
            .find((file) => fs.existsSync(file));
        assert.ok(yammm, 'a yammm binary is on PATH');
        const ext = instance();
        ext.writeServer(`#!/bin/sh\nsleep 1\nexec '${yammm}' "$@"\n`);
        ext.activate();
        await ext.awaitStarted(1);
        ext.servers[0].kill();
        const restarting = await pollUntil(() => (ext.servers.length === 2 ? true : undefined), 10_000, 10);
        assert.ok(restarting, 'the client restarts the crashed server');
        await ext.close();
        assert.strictEqual(ext.live(), 0, `${ext.live()} of ${ext.servers.length} servers outlived the extension`);
    });

    test('a prompt answered after the extension closes starts no server', async () => {
        const ext = instance();
        ext.activate();
        await ext.awaitStarted(1);
        ext.fire('yammm.lsp');
        await ext.close();
        ext.answer('Restart');
        await pollUntil(() => (ext.servers.length > 1 ? true : undefined), 3_000);
        assert.strictEqual(ext.servers.length, 1, 'a server started after the extension closed');
        assert.strictEqual(ext.live(), 0);
    });

    test('a start the server never answers holds no restart or deactivate', async () => {
        const yammm = (process.env.PATH ?? '')
            .split(path.delimiter)
            .map((dir) => path.join(dir, 'yammm'))
            .find((file) => fs.existsSync(file));
        assert.ok(yammm, 'a yammm binary is on PATH');
        const ext = instance();
        ext.writeServer('#!/bin/sh\nexec sleep 120\n');
        ext.activate();
        await pollUntil(() => (ext.servers.length === 1 ? true : undefined), 10_000);
        ext.writeServer(`#!/bin/sh\nexec '${yammm}' "$@"\n`);
        ext.fire('yammm.lsp');
        ext.answer('Restart');
        await ext.awaitStarted(1);
        const closed = await Promise.race([
            ext.close().then(() => true),
            new Promise<boolean>((resolve) => setTimeout(() => resolve(false), 10_000)),
        ]);
        assert.ok(closed, 'deactivate settled');
        assert.strictEqual(ext.live(), 0, `${ext.live()} of ${ext.servers.length} servers outlived the extension`);
        assert.strictEqual(ext.servers.length, 2, 'the library restarted a server the extension ended');
        assert.deepStrictEqual(
            ext.errors.filter((e) => e.startsWith('YAMMM:')),
            [],
            'a start the extension ended raises no error of its own'
        );
    });

    test('a close while the library prepares a start leaves no server', async () => {
        const slowLstat = (p: fs.PathLike, cb: (e: NodeJS.ErrnoException | null, s: fs.Stats) => void) =>
            setTimeout(() => fs.lstat(p, cb), 5000);
        const ext = new Instance({ fs: { ...fs, lstat: slowLstat } });
        instances.push(ext);
        ext.activate();
        await new Promise((resolve) => setTimeout(resolve, 500));
        await ext.close();
        await new Promise((resolve) => setTimeout(resolve, 6000));
        assert.strictEqual(ext.live(), 0, `${ext.live()} of ${ext.servers.length} servers outlived the extension`);
    });

    test('a restart step running when the extension closes starts no client', async () => {
        const ext = instance();
        ext.activate();
        await ext.awaitStarted(1);
        ext.fire('yammm.lsp');
        ext.answer('Restart');
        await tick();
        await ext.close();
        assert.strictEqual(ext.servers.length, 1, 'a server started after the extension closed');
    });

    test('a server that outlives its exit is ended at close', async () => {
        const yammm = (process.env.PATH ?? '')
            .split(path.delimiter)
            .map((dir) => path.join(dir, 'yammm'))
            .find((file) => fs.existsSync(file));
        assert.ok(yammm, 'a yammm binary is on PATH');
        const ext = instance();
        ext.writeServer(`#!/bin/sh\n'${yammm}' "$@"\nexec sleep 30\n`);
        ext.activate();
        await ext.awaitStarted(1);
        const closing = Date.now();
        await ext.close();
        assert.strictEqual(ext.live(), 0, 'the server outlived the extension');
        const took = Date.now() - closing;
        assert.ok(took < 3_500, `the server was ended ${took} ms after the stop began, want about 2000`);
    });

    test('a server whose initialize fails is ended', async () => {
        const ext = instance();
        const body = '{"jsonrpc":"2.0","id":0,"error":{"code":-32603,"message":"initialize refused"}}';
        ext.writeServer(
            '#!/bin/sh\nIFS= read -r header\nIFS= read -r blank\n' +
                `printf 'Content-Length: ${body.length}\\r\\n\\r\\n%s' '${body}'\nexec sleep 30\n`
        );
        ext.activate();
        const failed = await pollUntil(
            () => ext.errors.find((e) => e.startsWith('YAMMM: Failed to start language server')),
            10_000
        );
        assert.ok(failed, `the start did not fail: ${ext.errors.join('; ')}`);
        const ended = await pollUntil(() => (ext.live() === 0 ? true : undefined), 6_000);
        assert.ok(ended, 'the server outlived its failed start');
        assert.strictEqual(ext.servers.length, 1);
    });

    test('a server whose connection closes is ended', async () => {
        const yammm = (process.env.PATH ?? '')
            .split(path.delimiter)
            .map((dir) => path.join(dir, 'yammm'))
            .find((file) => fs.existsSync(file));
        assert.ok(yammm, 'a yammm binary is on PATH');
        const ext = instance();
        const close = writeClosingServer(ext, yammm);
        ext.activate();
        await ext.awaitStarted(1);
        fs.writeFileSync(close, '');
        const first = ext.servers[0];
        const ended = await pollUntil(() => (first.exitCode !== null || first.signalCode !== null ? true : undefined), 8_000);
        assert.ok(ended, 'the server outlived its closed connection');
        await ext.close();
        assert.strictEqual(ext.live(), 0, `${ext.live()} of ${ext.servers.length} servers outlived the extension`);
    });

    test('a close while the library restarts a server ends the old server too', async () => {
        const yammm = (process.env.PATH ?? '')
            .split(path.delimiter)
            .map((dir) => path.join(dir, 'yammm'))
            .find((file) => fs.existsSync(file));
        assert.ok(yammm, 'a yammm binary is on PATH');
        const ext = instance();
        const close = writeClosingServer(ext, yammm);
        ext.activate();
        await ext.awaitStarted(1);
        fs.writeFileSync(close, '');
        const restarted = await pollUntil(() => (ext.servers.length >= 2 ? true : undefined), 10_000, 10);
        assert.ok(restarted, 'the library restarts a server whose connection closed');
        await ext.extension.deactivate();
        const alive = ext.servers.filter((s) => s.exitCode === null && s.signalCode === null && !s.killed);
        assert.strictEqual(alive.length, 0, `${alive.length} of ${ext.servers.length} servers outlived deactivate`);
    });

    test('a kill the system refuses is logged, not thrown', async () => {
        const ext = instance();
        ext.writeServer('#!/bin/sh\nexec sleep 120\n');
        ext.refuseKill = true;
        ext.activate();
        await pollUntil(() => (ext.servers.length === 1 ? true : undefined), 10_000);
        await assert.doesNotReject(async () => ext.extension.deactivate());
        const refused = ext.lines.find((l) => l.text.includes('EPERM'));
        assert.strictEqual(refused?.level, 'error', 'the refused kill is logged as an error');
        assert.strictEqual(ext.live(), 1);
    });

    test('a server that cannot be spawned fails its start', async () => {
        const ext = instance();
        ext.writeServer('#!/nonexistent/sh\n');
        ext.activate();
        const failed = await pollUntil(
            () => ext.errors.find((e) => e.startsWith('YAMMM: Failed to start language server')),
            10_000
        );
        assert.ok(failed, `the start did not fail: ${ext.errors.join('; ')}`);
        await ext.close();
    });

    test('a restart during a start stops the first server by the protocol', async () => {
        const ext = instance();
        ext.activate();
        ext.fire('yammm.lsp');
        ext.answer('Restart');
        await ext.awaitStarted(2);
        await ext.close();
        const shutdowns = ext.lines.filter((l) => l.text.includes('"msg":"shutdown request received"'));
        assert.strictEqual(shutdowns.length, 2, 'each server was asked to shut down');
    });
});
