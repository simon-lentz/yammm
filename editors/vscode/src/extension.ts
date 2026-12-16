import * as path from 'path';
import * as os from 'os';
import * as fs from 'fs';
import * as readline from 'readline';
import { ChildProcess, spawn } from 'child_process';
import { once } from 'events';
import { Readable } from 'stream';
import {
    workspace,
    ConfigurationChangeEvent,
    Disposable,
    ExtensionContext,
    FileSystemWatcher,
    window,
    LogOutputChannel,
} from 'vscode';
import { CloseAction, LanguageClient, State } from 'vscode-languageclient/node';

let controller: ServerController | undefined;
let outputChannel: LogOutputChannel;

export function activate(context: ExtensionContext) {
    outputChannel = window.createOutputChannel('YAMMM', { log: true });
    outputChannel.info('YAMMM extension activating...');
    const server = new ServerController(context);
    controller = server;
    context.subscriptions.push(
        outputChannel,
        server,
        workspace.onDidChangeConfiguration((e) => server.configurationChanged(e))
    );
    void server.restart();
}

export function deactivate(): Thenable<void> | undefined {
    return controller?.close();
}

// startWait bounds how long a stop waits for a start in progress: a server that never answers initialize would
// hold every later start and stop. It is also how long a server the client is done with has to exit.
const startWait = 2000;

// stopWait bounds a stop by the protocol. It is the library's default, which its own stops use.
const stopWait = 2000;

// ServerController owns the language client. Its starts and stops run one at a time, its file watchers outlive
// every client, and once closed it starts no client.
class ServerController implements Disposable {
    private client: LanguageClient | undefined;
    private queue: Promise<void> = Promise.resolve();
    private prompting = false;
    private closed = false;
    private readonly watchers: FileSystemWatcher[];
    private readonly servers = new WeakMap<LanguageClient, ChildProcess>();
    private readonly endings = new WeakMap<ChildProcess, Promise<void>>();
    private readonly pending = new Set<Promise<void>>();

    constructor(private readonly context: ExtensionContext) {
        // A yammm.mod created, edited or deleted moves the module root of every schema beneath it, and the
        // server caches no root, so this event is its only signal that resolution changed.
        this.watchers = [
            workspace.createFileSystemWatcher('**/*.yammm'),
            workspace.createFileSystemWatcher('**/yammm.mod'),
        ];
    }

    restart(): Promise<void> {
        return this.enqueue(async () => {
            await this.stopClient();
            if (!this.closed) {
                this.startClient();
            }
        });
    }

    close(): Promise<void> {
        this.closed = true;
        return this.enqueue(() => this.stopClient());
    }

    // A change made while the prompt is open needs no prompt of its own: a restart reads the settings when it runs.
    async configurationChanged(e: ConfigurationChangeEvent): Promise<void> {
        if (!e.affectsConfiguration('yammm.lsp') || this.prompting) {
            return;
        }
        this.prompting = true;
        let action: string | undefined;
        try {
            action = await window.showInformationMessage(
                'YAMMM configuration changed. Restart language server?',
                'Restart',
                'Later'
            );
        } finally {
            this.prompting = false;
        }
        if (action === 'Restart') {
            await this.restart();
        }
    }

    dispose(): void {
        for (const watcher of this.watchers) {
            watcher.dispose();
        }
    }

    private enqueue(step: () => Promise<void>): Promise<void> {
        const run = this.queue.then(step);
        this.queue = run.catch(() => undefined);
        return run;
    }

    private startClient(): void {
        const serverPath = getServerPath(this.context);
        if (!serverPath) {
            void window.showErrorMessage(
                'YAMMM: Could not find the yammm binary. Please configure yammm.lsp.serverPath or install the binary.'
            );
            return;
        }
        outputChannel.info(`Using server: ${serverPath}`);

        const args = serverArgs();
        const spawnServer = () => this.spawnServer(client, serverPath, args);
        const client: LanguageClient = new LanguageClient('yammm', 'YAMMM Language Server', spawnServer, {
            documentSelector: [
                { scheme: 'file', language: 'yammm' },
                { scheme: 'file', language: 'markdown' },
            ],
            synchronize: { fileEvents: this.watchers },
            outputChannel: outputChannel,
            traceOutputChannel: outputChannel,
            stdioOptions: { stdout: logByLevel, stderr: logByLevel },
            errorHandler: {
                error: (error, message, count) => crashes.error(error, message, count),
                // A server is not restarted when it closes after the controller stopped its client or ended it.
                closed: () =>
                    this.client === client && !this.ended(client)
                        ? crashes.closed()
                        : { action: CloseAction.DoNotRestart, handled: true },
            },
        });
        const crashes = client.createDefaultErrorHandler();
        // The library stops a client by itself too, and it ends no server it did not spawn. A client that leaves
        // Running may still be stopping its server by the protocol.
        client.onDidChangeState(({ oldState, newState }) => {
            const server = this.servers.get(client);
            if (this.client === client && server && (newState === State.Stopped || newState === State.StartFailed)) {
                void this.end(server, oldState === State.Running ? stopWait + startWait : startWait);
            }
        });
        this.client = client;
        client.start().then(
            () => outputChannel.info('YAMMM Language Server started'),
            (error: unknown) => {
                if (this.client !== client) {
                    return;
                }
                outputChannel.error(`Failed to start language server: ${error}`);
                void window.showErrorMessage(`YAMMM: Failed to start language server: ${error}`);
            }
        );
    }

    // spawnServer starts a server for client. The controller spawns it, not the library, so that a stop can end
    // the server of a client that still starts.
    private async spawnServer(client: LanguageClient, command: string, args: string[]): Promise<ChildProcess> {
        const server = spawn(command, args);
        this.servers.set(client, server);
        // A ChildProcess throws an 'error' event no listener takes, and kill reports a refused signal as one.
        server.on('error', (error) => outputChannel.error(`Server process error: ${error}`));
        server.on('exit', (code, signal) => {
            if (code === 0) {
                outputChannel.info('Server process exited successfully');
            } else if (code !== null) {
                outputChannel.error(`Server process exited with code ${code}.`);
            } else {
                outputChannel.error(`Server process exited with signal ${signal}.`);
            }
        });
        if (server.pid === undefined) {
            const [error] = (await once(server, 'error')) as [Error];
            throw error;
        }
        return server;
    }

    // The library stops a running client alone. A start in progress is waited for up to startWait and then
    // ended by its server. A stop waits for the end of every server the controller is ending.
    private async stopClient(): Promise<void> {
        const client = this.client;
        this.client = undefined;
        if (!client) {
            return;
        }
        const starting = client.state === State.Starting ? client.start().catch(() => undefined) : undefined;
        if (starting && !(await settlesWithin(starting, startWait))) {
            this.servers.get(client)?.kill();
        } else {
            if (client.isRunning()) {
                try {
                    await client.stop(stopWait);
                } catch (error) {
                    outputChannel.error(`Failed to stop language server: ${error}`);
                }
            }
            const server = this.servers.get(client);
            if (server) {
                void this.end(server, startWait);
            }
        }
        await Promise.all(this.pending);
    }

    // ended reports whether the controller is ending client's server.
    private ended(client: LanguageClient): boolean {
        const server = this.servers.get(client);
        return server !== undefined && this.endings.has(server);
    }

    // end kills server unless it exits within ms milliseconds. A server is ended once: a later call returns the
    // first call's promise.
    private end(server: ChildProcess, ms: number): Promise<void> {
        const started = this.endings.get(server);
        if (started) {
            return started;
        }
        const ending = settlesWithin(exited(server), ms).then((gone) => {
            if (!gone) {
                server.kill();
            }
        });
        this.endings.set(server, ending);
        this.pending.add(ending);
        void ending.then(() => this.pending.delete(ending));
        return ending;
    }
}

// exited settles once server has exited.
function exited(server: ChildProcess): Promise<unknown> {
    return server.exitCode !== null || server.signalCode !== null ? Promise.resolve() : once(server, 'exit');
}

// settlesWithin reports whether promise settles within ms milliseconds.
async function settlesWithin(promise: Promise<unknown>, ms: number): Promise<boolean> {
    let timer: ReturnType<typeof setTimeout> | undefined;
    const timeout = new Promise<boolean>((resolve) => {
        timer = setTimeout(() => resolve(false), ms);
    });
    try {
        return await Promise.race([promise.then(() => true), timeout]);
    } finally {
        clearTimeout(timer);
    }
}

function getServerPath(context: ExtensionContext): string | undefined {
    // First check user configuration
    // Pass first workspace folder as scope so folder-level .vscode/settings.json is included
    const config = workspace.getConfiguration('yammm.lsp', workspace.workspaceFolders?.[0]?.uri);
    const configuredPath = config.get<string>('serverPath');
    if (configuredPath && configuredPath.length > 0) {
        // Handle ~ expansion for user home directory
        let resolvedPath: string | undefined;
        if (configuredPath === '~') {
            // Bare ~ is a directory, not a binary - warn and fall through
            outputChannel.warn(
                'serverPath "~" is a directory, not a binary path. Falling back to bundled/PATH lookup.'
            );
            resolvedPath = undefined;
        } else if (configuredPath.startsWith('~/')) {
            resolvedPath = path.join(os.homedir(), configuredPath.slice(2));
        } else {
            resolvedPath = configuredPath;
        }

        // Validate the configured path if we have one
        if (resolvedPath) {
            // Resolve relative paths against first workspace folder
            // NOTE: In multi-root workspaces, use absolute paths for predictable behavior
            if (!path.isAbsolute(resolvedPath)) {
                const folders = workspace.workspaceFolders;
                if (folders && folders.length > 1) {
                    outputChannel.warn(
                        `serverPath is relative and multiple workspace folders detected. ` +
                            `Using first folder: ${folders[0].uri.fsPath}. Consider using an absolute path.`
                    );
                }
                const workspaceRoot = folders?.[0]?.uri.fsPath;
                if (workspaceRoot) {
                    resolvedPath = path.resolve(workspaceRoot, resolvedPath);
                } else {
                    outputChannel.warn(
                        `serverPath is relative but no workspace folder is open. Falling back to bundled/PATH lookup.`
                    );
                    resolvedPath = undefined;
                }
            }
        }

        if (resolvedPath) {
            if (!fs.existsSync(resolvedPath)) {
                outputChannel.warn(
                    `Configured serverPath does not exist: ${resolvedPath}. Falling back to bundled/PATH lookup.`
                );
            } else {
                // Verify it's a file, not a directory (directories can pass X_OK on Unix)
                // Wrap in try-catch to handle race condition if file is deleted between existsSync and statSync
                try {
                    const stat = fs.statSync(resolvedPath);
                    if (!stat.isFile()) {
                        outputChannel.warn(
                            `Configured serverPath is a directory, not a file: ${resolvedPath}. Falling back to bundled/PATH lookup.`
                        );
                    } else if (process.platform !== 'win32') {
                        // On Unix, verify execute permission (matching PATH lookup behavior)
                        try {
                            fs.accessSync(resolvedPath, fs.constants.X_OK);
                            return resolvedPath;
                        } catch {
                            outputChannel.warn(
                                `Configured serverPath is not executable: ${resolvedPath}. Falling back to bundled/PATH lookup.`
                            );
                        }
                    } else {
                        // Windows: no X_OK check needed
                        return resolvedPath;
                    }
                } catch {
                    outputChannel.warn(
                        `Could not stat serverPath (file may have been removed): ${resolvedPath}. Falling back to bundled/PATH lookup.`
                    );
                }
            }
        }
        // Fall through to bundled/PATH lookup if configured path is invalid
    }

    // Try to find bundled binary
    const platform = os.platform();
    const arch = os.arch();

    let binaryName = 'yammm';
    if (platform === 'win32') {
        binaryName = 'yammm.exe';
    }

    // Map platform/arch to binary directory name
    let platformDir: string;
    switch (platform) {
        case 'darwin':
            platformDir = arch === 'arm64' ? 'darwin-arm64' : 'darwin-amd64';
            break;
        case 'linux':
            platformDir = arch === 'arm64' ? 'linux-arm64' : 'linux-amd64';
            break;
        case 'win32':
            platformDir = arch === 'arm64' ? 'windows-arm64' : 'windows-amd64';
            break;
        default:
            outputChannel.error(`Unsupported platform: ${platform}`);
            return undefined;
    }

    const bundledPath = context.asAbsolutePath(
        path.join('bin', platformDir, binaryName)
    );

    if (fs.existsSync(bundledPath)) {
        // Ensure executable bit is set (Unix-like systems)
        if (process.platform !== 'win32') {
            try {
                fs.accessSync(bundledPath, fs.constants.X_OK);
            } catch {
                // Not executable, try to fix it
                try {
                    fs.chmodSync(bundledPath, 0o755);
                    outputChannel.info(`Set executable permission on ${bundledPath}`);
                } catch (chmodErr) {
                    outputChannel.warn(`Could not set executable permission: ${chmodErr}`);
                }
            }
        }
        return bundledPath;
    }

    // Try PATH as fallback
    const pathEnv = process.env.PATH || '';
    const pathDirs = pathEnv.split(path.delimiter);
    for (const dir of pathDirs) {
        const candidate = path.join(dir, binaryName);
        if (fs.existsSync(candidate)) {
            // Verify it's a file, not a directory (directories can pass X_OK on Unix)
            try {
                const stat = fs.statSync(candidate);
                if (!stat.isFile()) {
                    continue; // Skip directories and special files
                }
            } catch {
                continue; // File was deleted or error checking - skip
            }

            // On Unix, verify execute permission (3.2)
            if (process.platform !== 'win32') {
                try {
                    fs.accessSync(candidate, fs.constants.X_OK);
                } catch {
                    continue; // Skip non-executable files
                }
            }
            return candidate;
        }
    }

    return undefined;
}

function serverArgs(): string[] {
    // Pass first workspace folder as scope so folder-level .vscode/settings.json is included
    const folderScope = workspace.workspaceFolders?.[0]?.uri;
    const config = workspace.getConfiguration('yammm.lsp', folderScope);
    const logLevel = config.get<string>('logLevel', 'info');
    const logFileConfig = config.get<string>('logFile', '');
    const moduleRootConfig = config.get<string>('moduleRoot', '');

    // Resolve moduleRoot with ~ expansion and relative path handling
    let moduleRoot: string | undefined;
    if (moduleRootConfig && moduleRootConfig.length > 0) {
        if (moduleRootConfig === '~') {
            // ~ alone is valid (home directory)
            moduleRoot = os.homedir();
        } else if (moduleRootConfig.startsWith('~/')) {
            moduleRoot = path.join(os.homedir(), moduleRootConfig.slice(2));
        } else {
            moduleRoot = moduleRootConfig;
        }

        // Resolve relative paths against first workspace folder
        if (moduleRoot && !path.isAbsolute(moduleRoot)) {
            const folders = workspace.workspaceFolders;
            if (folders && folders.length > 1) {
                outputChannel.warn(
                    `moduleRoot is relative with multiple workspace folders. ` +
                    `Using first folder: ${folders[0].uri.fsPath}.`
                );
            }
            const workspaceRoot = folders?.[0]?.uri.fsPath;
            if (workspaceRoot) {
                moduleRoot = path.resolve(workspaceRoot, moduleRoot);
            } else {
                outputChannel.warn(
                    `moduleRoot is relative but no workspace folder is open. Ignoring.`
                );
                moduleRoot = undefined;
            }
        }

        // Verify path exists and is a directory
        if (moduleRoot) {
            if (!fs.existsSync(moduleRoot)) {
                outputChannel.warn(
                    `moduleRoot does not exist: ${moduleRoot}. Ignoring.`
                );
                moduleRoot = undefined;
            } else {
                try {
                    const stat = fs.statSync(moduleRoot);
                    if (!stat.isDirectory()) {
                        outputChannel.warn(
                            `moduleRoot is not a directory: ${moduleRoot}. Ignoring.`
                        );
                        moduleRoot = undefined;
                    }
                } catch {
                    outputChannel.warn(
                        `Could not stat moduleRoot: ${moduleRoot}. Ignoring.`
                    );
                    moduleRoot = undefined;
                }
            }
        }
    }

    // Resolve logFile with ~ expansion and relative path handling
    let logFile: string | undefined;
    if (logFileConfig && logFileConfig.length > 0) {
        if (logFileConfig.startsWith('~/')) {
            logFile = path.join(os.homedir(), logFileConfig.slice(2));
        } else {
            logFile = logFileConfig;
        }

        // Resolve relative paths against first workspace folder
        if (logFile && !path.isAbsolute(logFile)) {
            const folders = workspace.workspaceFolders;
            if (folders && folders.length > 1) {
                outputChannel.warn(
                    `logFile is relative with multiple workspace folders. ` +
                    `Using first folder: ${folders[0].uri.fsPath}.`
                );
            }
            const workspaceRoot = folders?.[0]?.uri.fsPath;
            if (workspaceRoot) {
                logFile = path.resolve(workspaceRoot, logFile);
            } else {
                outputChannel.warn(
                    `logFile is relative but no workspace folder is open. Ignoring.`
                );
                logFile = undefined;
            }
        }

        // Verify parent directory exists (file will be created by server)
        if (logFile) {
            const logDir = path.dirname(logFile);
            if (!fs.existsSync(logDir)) {
                outputChannel.warn(
                    `logFile parent directory does not exist: ${logDir}. Ignoring.`
                );
                logFile = undefined;
            }
        }

        if (logFile) {
            outputChannel.info(`Using log file: ${logFile}`);
        }
    }

    const args = ['lsp', '--log-level', logLevel, '--stdio'];
    if (moduleRoot) {
        args.push('--module-root', moduleRoot);
    }
    if (logFile) {
        args.push('--log-file', logFile);
    }
    return args;
}

// logByLevel writes each line the server prints at the level of its slog record. A line that is no record is
// an error.
function logByLevel(input: Readable, channel: LogOutputChannel): void {
    readline
        .createInterface({ input, crlfDelay: Infinity, terminal: false, historySize: 0 })
        .on('line', (line: string) => {
            const level = slogLevel(line);
            if (level === undefined || level >= 8) {
                channel.error(line);
            } else if (level >= 4) {
                channel.warn(line);
            } else if (level >= 0) {
                channel.info(line);
            } else if (level >= -4) {
                channel.debug(line);
            } else {
                channel.trace(line);
            }
        });
}

const slogLevels: Record<string, number> = { DEBUG: -4, INFO: 0, WARN: 4, ERROR: 8 };

// slogLevel reads a JSON record's level as slog writes it: a name and an optional offset, as in DEBUG-4.
function slogLevel(line: string): number | undefined {
    let record: unknown;
    try {
        record = JSON.parse(line);
    } catch {
        return undefined;
    }
    const level = (record as { level?: unknown } | null)?.level;
    const m = typeof level === 'string' ? /^(DEBUG|INFO|WARN|ERROR)([+-]\d+)?$/.exec(level) : null;
    return m ? slogLevels[m[1]] + Number(m[2] ?? 0) : undefined;
}
