const path = require('node:path')
const fs = require('node:fs')
const os = require('node:os')
const crypto = require('node:crypto')
const { spawn } = require('node:child_process')
const vscode = require('vscode')
const { LspClient } = require('./lsp-client')
const { appendScriptArguments, compareVersions, discoverEntrypoints, findProjectRoot, parseVersionLine, preferredProjectRoot, readExternalModules, readHelpers, relativeScript, resolveProjectEntrypoint } = require('./project')
const { decisionLensTitle, analyzedLineMatches } = require('./semantic')
const { CUSTOM_ANSWER_VALUE, actionableQuestions, buildQuestionQuickPickItems, formatPlanSummary, formatIntentGraphReport, isValidConnectorName, buildDryRunArgs, buildRefineArgs, buildConnectorAddArgs } = require('./plan')
const { StreamStore, canStopStream, timeSummary, traceLine } = require('./streams')
const { StreamControlServer } = require('./streams-server')

const LANGUAGE_ID = 'sos'
const DOCUMENT_SELECTOR = [{ language: LANGUAGE_ID }]
const JEV_SECRET_KEY = 'sysonescript.jevApiKey'

let extensionState

function isSysOneScript(document) {
  return document.languageId === LANGUAGE_ID || document.fileName.toLowerCase().endsWith('.sos')
}

function position(value) {
  return new vscode.Position(value?.line || 0, value?.character || 0)
}

function range(value) {
  if (!value) return undefined
  return new vscode.Range(position(value.start), position(value.end))
}

function uri(value) {
  return value ? vscode.Uri.parse(value) : undefined
}

function markdown(value) {
  if (value === undefined || value === null) return undefined
  if (typeof value === 'string') return new vscode.MarkdownString(value)
  if (Array.isArray(value)) {
    const result = new vscode.MarkdownString()
    for (const part of value) {
      if (result.value) result.appendMarkdown('\n\n')
      result.appendMarkdown(markdownValue(part))
    }
    return result
  }
  return new vscode.MarkdownString(markdownValue(value))
}

function markdownValue(value) {
  if (typeof value === 'string') return value
  if (value?.value !== undefined) {
    if (value.language) return `\n\n\`\`\`${value.language}\n${value.value}\n\`\`\``
    return String(value.value)
  }
  return String(value)
}

function completionKind(kind) {
  const kinds = {
    1: vscode.CompletionItemKind.Text,
    2: vscode.CompletionItemKind.Method,
    3: vscode.CompletionItemKind.Function,
    4: vscode.CompletionItemKind.Constructor,
    5: vscode.CompletionItemKind.Field,
    6: vscode.CompletionItemKind.Variable,
    7: vscode.CompletionItemKind.Class,
    8: vscode.CompletionItemKind.Interface,
    9: vscode.CompletionItemKind.Module,
    10: vscode.CompletionItemKind.Property,
    13: vscode.CompletionItemKind.Value,
    14: vscode.CompletionItemKind.Keyword,
    15: vscode.CompletionItemKind.Snippet,
    17: vscode.CompletionItemKind.Reference,
    18: vscode.CompletionItemKind.File,
    19: vscode.CompletionItemKind.Folder,
    20: vscode.CompletionItemKind.Enum,
    21: vscode.CompletionItemKind.EnumMember,
    22: vscode.CompletionItemKind.Constant,
    23: vscode.CompletionItemKind.Struct,
    24: vscode.CompletionItemKind.Event,
    25: vscode.CompletionItemKind.Operator,
    26: vscode.CompletionItemKind.TypeParameter,
  }
  return kinds[kind] || vscode.CompletionItemKind.Text
}

function textEdit(value) {
  if (!value) return undefined
  return new vscode.TextEdit(range(value.range), value.newText || '')
}

function workspaceEdit(value) {
  if (!value) return undefined
  const edit = new vscode.WorkspaceEdit()
  for (const [documentUri, edits] of Object.entries(value.changes || {})) {
    edit.set(uri(documentUri), (edits || []).map(textEdit).filter(Boolean))
  }
  return edit
}

function command(value) {
  if (!value?.command) return undefined
  return { command: value.command, title: value.title || value.command, arguments: value.arguments || [] }
}

function location(value) {
  if (!value?.uri || !value.range) return undefined
  return new vscode.Location(uri(value.uri), range(value.range))
}

function configuration() {
  return vscode.workspace.getConfiguration('sysonescript')
}

function workspaceRoot() {
  const folder = vscode.workspace.workspaceFolders?.[0]
  return folder?.uri.fsPath || undefined
}

function panelProjectRoot() {
  const activeFile = fileFor(vscode.window.activeTextEditor?.document.uri)
  return preferredProjectRoot(workspaceRoot(), activeFile)
}

function serverCwd() {
  const configured = configuration().get('server.cwd', '')
  if (!configured) return workspaceRoot()
  const expanded = configured.replace(/\$\{workspaceFolder\}/g, workspaceRoot() || process.cwd())
  return path.isAbsolute(expanded) ? expanded : path.resolve(workspaceRoot() || process.cwd(), expanded)
}

function bundledServerCommand(extensionPath) {
  const executable = process.platform === 'win32' ? 'sos.exe' : 'sos'
  const bundled = path.join(extensionPath, 'bin', executable)
  return fs.existsSync(bundled) ? bundled : executable
}

function serverEnvironment() {
  const configured = configuration().get('server.env', {})
  const env = { ...process.env }
  for (const [name, value] of Object.entries(configured || {})) {
    if (value === null || value === undefined) delete env[name]
    else env[name] = String(value)
  }
  if (extensionState?.jevToken) env.TYPESAFE_API_KEY = extensionState.jevToken
  return env
}

function runnerCommand() {
  const configured = configuration().get('runner.command', '')
  if (configured) return configured
  const executable = process.platform === 'win32' ? 'sos.exe' : 'sos'
  const bundled = path.join(extensionState.extensionPath, 'bin', executable)
  return fs.existsSync(bundled) ? bundled : executable
}

function resourcePath(resource) {
  const value = resource?.fsPath || resource?.path || resource?.resource || resource
  return typeof value === 'string' ? value : undefined
}

function projectFor(resource) {
  const value = resourcePath(resource) || workspaceRoot()
  return findProjectRoot(value) || (value && fs.existsSync(value) && fs.statSync(value).isDirectory() ? value : workspaceRoot())
}

function fileFor(resource) {
  const value = resourcePath(resource)
  if (typeof value !== 'string') return undefined
  try { return fs.statSync(value).isDirectory() ? undefined : value } catch { return undefined }
}

function configuredEntry(root) {
  const configured = configuration().get('project.entry', '')
  if (!configured || !root) return undefined
  const candidate = resolveProjectEntrypoint(root, configured)
  return candidate && relativeScript(root, candidate) === configured.replace(/\\/g, '/') ? candidate : undefined
}

function activeProjectFile(root) {
  const file = fileFor(vscode.window.activeTextEditor?.document.uri)
  if (!file || !isSysOneScript({ fileName: file, languageId: LANGUAGE_ID })) return undefined
  return projectFor(file) === root ? file : undefined
}

function projectEntrypoint(resource) {
  const root = resourcePath(resource) ? projectFor(resource) : panelProjectRoot()
  if (!root) {
    vscode.window.showErrorMessage('Open a SysOneScript project folder first.')
    return undefined
  }
  const file = configuredEntry(root) || activeProjectFile(root) || resolveProjectEntrypoint(root)
  if (!file) {
    vscode.window.showErrorMessage(`No .sos entrypoint was found in ${root}.`)
    return undefined
  }
  return { root, file }
}

function entrypointDescription(root) {
  const configured = configuredEntry(root)
  if (configured) return relativeScript(root, configured)
  const active = activeProjectFile(root)
  if (active) return `${relativeScript(root, active)} · active`
  const candidates = discoverEntrypoints(root)
  if (candidates.length === 1) return relativeScript(root, candidates[0])
  if (candidates.length > 1) return `${relativeScript(root, candidates[0])} · auto`
  return 'none found'
}

async function selectEntrypoint(resource) {
  const root = projectFor(resource)
  if (!root) return
  const candidates = discoverEntrypoints(root)
  const options = [
    { label: 'Auto-detect on each project action', description: 'Do not pin an entrypoint', file: '' },
    ...candidates.map(file => ({ label: relativeScript(root, file), description: 'Pin as the project entrypoint', file })),
  ]
  const picked = await vscode.window.showQuickPick(options, { placeHolder: 'Choose the project entrypoint' })
  if (!picked) return
  const value = picked.file ? relativeScript(root, picked.file) : ''
  await configuration().update('project.entry', value, vscode.ConfigurationTarget.Workspace)
  extensionState.tree.refresh()
}

function saveWorkspace() {
  return vscode.workspace.saveAll().catch(() => false)
}

function requireTrustedWorkspace() {
  if (vscode.workspace.isTrusted) return true
  vscode.window.showWarningMessage('Trust this workspace before running, building, debugging, or invoking SysOneScript project helpers.')
  return false
}

function runInTerminal(args, cwd, label, commandOverride) {
	const state = extensionState
	const output = state.output
  const emitter = new vscode.EventEmitter()
  let child
  const write = text => {
    const value = String(text).replace(/\n/g, '\r\n')
    emitter.fire(value)
    output.append(String(text))
  }
  const pty = {
    name: 'SysOneScript',
    onDidWrite: emitter.event,
    open() {
      child = spawn(commandOverride || runnerCommand(), args, {
        cwd,
        env: serverEnvironment(),
        stdio: ['pipe', 'pipe', 'pipe'],
        windowsHide: true,
      })
		state.processes.add(child)
      updateRunningUI()
      child.stdout.on('data', chunk => write(chunk.toString()))
      child.stderr.on('data', chunk => write(chunk.toString()))
      child.on('error', error => write(`SysOneScript could not start: ${error.message}\n`))
      child.on('close', code => {
			state.processes.delete(child)
        updateRunningUI()
        write(`\n[${label} exited with code ${code ?? 'unknown'}]\n`)
        emitter.fire('\x1b[?25h')
      })
    },
    close() {
      if (child && !child.killed) child.kill()
    },
  }
  const terminal = vscode.window.createTerminal({ name: `SysOneScript: ${label}`, cwd, pty })
  terminal.show(true)
  return terminal
}

function setPanelRun(action, value) {
  if (!extensionState?.panelRuns) return
  extensionState.panelRuns.set(action, value)
  updateRunningUI()
}

function updateRunningUI() {
  extensionState?.tree?.refresh()
}

function runPanelProcess(action, args, cwd, label, commandOverride, onClose, extraEnvironment = {}) {
	const state = extensionState
  const command = commandOverride || runnerCommand()
  const output = state.runOutput
  output.clear()
  output.appendLine(`SysOneScript · ${label}`)
  output.appendLine(`$ ${path.basename(command)} ${args.join(' ')}`)
  output.appendLine('')
  output.show(true)
  setPanelRun(action, { status: 'running', label: `${label} · running` })
  const child = spawn(command, args, { cwd, env: {...serverEnvironment(), ...extraEnvironment}, stdio: ['ignore', 'pipe', 'pipe'], windowsHide: true })
	state.processes.add(child)
  updateRunningUI()
  state.actionProcesses.set(action, child)
  child.stdout.on('data', chunk => output.append(chunk.toString()))
  child.stderr.on('data', chunk => output.append(chunk.toString()))
  child.on('error', error => {
    output.appendLine(`SysOneScript could not start: ${error.message}`)
    if (state.actionProcesses.get(action) === child) setPanelRun(action, { status: 'failed', label: `${label} · failed` })
  })
  child.on('close', code => {
		state.processes.delete(child)
    updateRunningUI()
    const stopped = state.stoppedProcesses.delete(child)
    output.appendLine('')
    output.appendLine(`[${label} ${stopped ? 'stopped' : code === 0 ? 'completed' : `exited with code ${code ?? 'unknown'}`}]`)
    if (state.actionProcesses.get(action) === child) {
      state.actionProcesses.delete(action)
      setPanelRun(action, stopped
        ? { status: 'stopped', label: `${label} · stopped` }
        : { status: code === 0 ? 'success' : 'failed', label: `${label} · ${code === 0 ? 'done' : `exit ${code ?? 'unknown'}`}` })
    }
    onClose?.(code)
  })
  return child
}

function showRunOutput() {
  extensionState.runOutput.show(true)
}

async function runProject(resource) {
	if (!requireTrustedWorkspace()) return
  const selected = projectEntrypoint(resource)
  if (!selected) return
  if (!await saveWorkspace()) {
    vscode.window.showWarningMessage('Run canceled because the workspace could not be saved.')
    return
  }
  const scriptArgs = await promptScriptArguments(selected.file, 'Run')
  if (scriptArgs === undefined) return
  await runWithAnalysisCapture(selected.file, selected.root, `Run ${relativeScript(selected.root, selected.file)}`, scriptArgs)
}

async function runFile(resource) {
	if (!requireTrustedWorkspace()) return
  const file = fileFor(resource) || fileFor(vscode.window.activeTextEditor?.document.uri)
  if (!file || !isSysOneScript({ fileName: file, languageId: LANGUAGE_ID })) {
    vscode.window.showInformationMessage('Choose a .sos file to run.')
    return
  }
  const root = projectFor(file)
  if (!root) return runProject(resource)
  if (!await saveWorkspace()) {
    vscode.window.showWarningMessage('Run canceled because the workspace could not be saved.')
    return
  }
  const scriptArgs = await promptScriptArguments(file, 'Run')
  if (scriptArgs === undefined) return
  await runWithAnalysisCapture(file, root, `Run ${relativeScript(root, file)}`, scriptArgs)
}

async function runWithAnalysisCapture(file, root, label, scriptArgs = []) {
  const state = extensionState
  await state.streamControlReady
  const document = vscode.workspace.textDocuments.find(item => item.uri.fsPath === file) || await vscode.workspace.openTextDocument(file)
  const source = document?.getText()
  const version = document?.version
  const tempDir = fs.mkdtempSync(path.join(os.tmpdir(), 'sysonescript-analysis-'))
  try {
    const resolution = path.join(tempDir, 'resolution.json')
    const session = `run-${Date.now()}-${crypto.randomBytes(4).toString('hex')}`
    state.streamStore.begin(session, {label, root, file})
    state.streamsTree.refresh()
    const args = ['run', '--save-resolution', resolution]
    if (state.streamControlAddress) args.push('--stream-control', state.streamControlAddress, '--stream-session', session)
    const reviewed = state.semanticAnalyses.get(document.uri.toString())
    const usedReviewed = reviewed?.wholeSource && reviewed.version === version
    if (usedReviewed) {
      const inputResolution = path.join(tempDir, 'reviewed.json')
      fs.writeFileSync(inputResolution, JSON.stringify(reviewed.analysis, null, 2) + '\n', {mode:0o600})
      args.push('--resolution', inputResolution)
    }
    args.push(relativeScript(root, file))
    runPanelProcess('run', appendScriptArguments(args, scriptArgs), root, label, undefined, code => {
      state.streamStore.end(session, code)
      state.streamsTree.refresh()
      try {
        if (code === 0 && document && document.version === version && document.getText() === source) {
          const analysis = JSON.parse(fs.readFileSync(resolution, 'utf8'))
          const wholeSource = analysis.source_hash === crypto.createHash('sha256').update(source, 'utf8').digest('hex')
          if (!state.disposed && extensionState === state) {
            state.semanticAnalyses.set(document.uri.toString(), {version, analysis, wholeSource})
            state.semanticLensEmitter?.fire()
          }
        }
      } catch (error) {
        if (!state.disposed) state.output.appendLine(`Could not load post-run analysis: ${error.message}`)
      } finally {
        fs.rmSync(tempDir, {recursive:true, force:true})
      }
    }, state.streamControlAddress ? {SOS_STREAM_TOKEN: state.streamsServer.token} : {})
  } catch (error) {
    fs.rmSync(tempDir, {recursive:true, force:true})
    throw error
  }
}

async function checkProject(resource) {
	if (!requireTrustedWorkspace()) return
  const selected = projectEntrypoint(resource)
  if (!selected) return
	if (!await saveWorkspace()) return vscode.window.showWarningMessage('Check canceled because the workspace could not be saved.')
  runPanelProcess('check', ['check', relativeScript(selected.root, selected.file), '--editor'], selected.root, `Check ${relativeScript(selected.root, selected.file)}`)
}

async function buildProject(resource) {
	if (!requireTrustedWorkspace()) return
  const selected = projectEntrypoint(resource)
  if (!selected) return
  const defaultOutput = path.join(selected.root, 'bin', path.basename(selected.file, '.sos'))
	if (!await saveWorkspace()) return vscode.window.showWarningMessage('Build canceled because the workspace could not be saved.')
  runPanelProcess('build', ['build', relativeScript(selected.root, selected.file), '--output', relativeScript(selected.root, defaultOutput)], selected.root, `Build ${relativeScript(selected.root, selected.file)}`)
}

async function explainFile(resource) {
	if (!requireTrustedWorkspace()) return
  const file = fileFor(resource) || fileFor(vscode.window.activeTextEditor?.document.uri)
  if (!file) return
  const root = projectFor(file)
  if (!root) return
	if (!await saveWorkspace()) return vscode.window.showWarningMessage('Explain canceled because the workspace could not be saved.')
  runInTerminal(['explain', relativeScript(root, file)], root, `explain ${relativeScript(root, file)}`)
}

function captureRunner(args, cwd) {
  return new Promise((resolve, reject) => {
    const child = spawn(runnerCommand(), args, {cwd, env:serverEnvironment(), windowsHide:true})
    let stdout = '', stderr = ''
    child.stdout.on('data', chunk => { stdout += chunk })
    child.stderr.on('data', chunk => { stderr += chunk })
    child.on('error', reject)
    child.on('close', code => code === 0 ? resolve(stdout) : reject(new Error(stderr.trim() || `sos exited with code ${code}`)))
  })
}

async function canonicalizeActiveDocument() {
  const editor = vscode.window.activeTextEditor
  const document = editor?.document
  if (!editor || !document || !isSysOneScript(document)) return
  const source = document.getText()
  const version = document.version
  const serverGeneration = extensionState.serverGeneration
  try {
    await ensureDocument(document)
    let analyzed = extensionState.semanticAnalyses.get(document.uri.toString())
    if (!analyzed?.wholeSource || analyzed.version !== version) {
      const result = await request('sos/analyze', { textDocument: { uri: document.uri.toString() } })
      if (extensionState.serverGeneration !== serverGeneration) throw new Error('language server restarted during analysis; run the command again')
      analyzed = {version, analysis: result?.analysis, wholeSource:true}
      extensionState.semanticAnalyses.set(document.uri.toString(), analyzed)
    }
    const canonical = analyzed.analysis?.canonical
    if (!canonical) throw new Error('analysis did not produce canonical source')
    if (extensionState.serverGeneration !== serverGeneration || document.version !== version || document.getText() !== source) {
      throw new Error('document changed while canonicalization was running; run the command again')
    }
    const full = new vscode.Range(document.positionAt(0), document.positionAt(document.getText().length))
    const applied = await editor.edit(builder => builder.replace(full, canonical), {undoStopBefore:true, undoStopAfter:true})
    if (!applied) throw new Error('VS Code rejected the canonical edit')
    vscode.window.showInformationMessage('SysOneScript source is now canonical and deterministic.')
  } catch (error) {
    vscode.window.showErrorMessage(`Canonicalization failed: ${error.message}`)
  }
}

async function stopProcesses() {
	const state = extensionState
	state.debugEpoch++
	for (const child of state.processes) {
		state.stoppedProcesses.add(child)
		child.kill()
	}
	state.processes.clear()
	for (const session of state.debugSessions) {
		state.stoppedDebugSessions.add(session.id)
		await vscode.debug.stopDebugging(session)
	}
  for (const state of extensionState.panelRuns.values()) {
    if (state.status === 'running') {
      state.status = 'stopped'
      state.label = `${state.label} · stopped`
    }
  }
  extensionState.tree.refresh()
}

async function debugFile(resource) {
	if (!requireTrustedWorkspace()) return
  const file = fileFor(resource) || fileFor(vscode.window.activeTextEditor?.document.uri)
  if (!file) {
    vscode.window.showInformationMessage('Choose a .sos file to debug.')
    return
  }
  const root = projectFor(file)
  if (!root) return
	if (!await saveWorkspace()) return vscode.window.showWarningMessage('Debug canceled because the workspace could not be saved.')
  let args = []
  try {
    const source = fs.readFileSync(file, 'utf8')
    if (/^\s*command\b/m.test(source)) {
      const entered = await vscode.window.showInputBox({
        prompt: 'Optional SysOneScript command and arguments',
        placeHolder: 'for example: report --output reports',
        value: '',
      })
      if (entered === undefined) return
      args = splitScriptArguments(entered)
    }
  } catch {
    // The debug adapter will report a more useful source error if the file
    // disappears between the editor action and launch.
  }
  const debugEpoch = extensionState.debugEpoch
  await startDebugSession(vscode.workspace.getWorkspaceFolder(vscode.Uri.file(root)), {
    type: 'sysonescript',
    request: 'launch',
    name: `Debug ${path.basename(file)}`,
    program: file,
    cwd: root,
    args,
    stopOnEntry: false,
    __sysoneEpoch: debugEpoch,
  })
}

function splitScriptArguments(value) {
  const result = []
  const pattern = /"([^"\\]*(?:\\.[^"\\]*)*)"|'([^']*)'|(\S+)/g
  let match
  while ((match = pattern.exec(value)) !== null) result.push(match[1] ?? match[2] ?? match[3])
  return result
}

async function promptScriptArguments(file, action) {
  try {
    const source = fs.readFileSync(file, 'utf8')
    if (!/^\s*command\b/m.test(source)) return []
    const entered = await vscode.window.showInputBox({
      prompt: `${action} command and arguments`,
      placeHolder: 'for example: report team-tickets.json --output reports',
      value: '',
    })
    return entered === undefined ? undefined : splitScriptArguments(entered)
  } catch {
    return []
  }
}

async function debugProject(resource) {
	if (!requireTrustedWorkspace()) return
  const selected = projectEntrypoint(resource)
  if (!selected) return
	if (!await saveWorkspace()) return vscode.window.showWarningMessage('Debug canceled because the workspace could not be saved.')
  setPanelRun('debug', { status: 'running', label: `Debug ${relativeScript(selected.root, selected.file)} · running` })
  const state = extensionState
  const debugEpoch = state.debugEpoch
  const started = await startDebugSession(vscode.workspace.getWorkspaceFolder(vscode.Uri.file(selected.root)), {
    type: 'sysonescript', request: 'launch', name: `Debug ${path.basename(selected.file)}`, program: selected.file, cwd: selected.root, args: [], stopOnEntry: false,
    __sysoneEpoch: debugEpoch,
  })
  if (!started && extensionState === state && state.debugEpoch === debugEpoch) setPanelRun('debug', { status: 'failed', label: 'Debug failed to start' })
}

async function startDebugSession(folder, configuration) {
  const state = extensionState
  if (!state || state.disposed) return false
  configuration.__sysoneLaunchId = configuration.__sysoneLaunchId || `launch-${Date.now()}-${crypto.randomBytes(4).toString('hex')}`
  const launch = vscode.debug.startDebugging(folder, configuration)
  state.debugLaunches.add(launch)
  try {
    const started = await launch
    if (!started) endPendingDebugStream(state, configuration.__sysoneLaunchId, 1)
    return started
  } finally {
    state.debugLaunches.delete(launch)
  }
}

function endPendingDebugStream(state, launchId, exitCode, endSession = true) {
  const pending = launchId ? state?.pendingDebugStreams.get(launchId) : undefined
  if (!pending) return
  clearTimeout(pending.timer)
  state.pendingDebugStreams.delete(launchId)
  if (endSession) {
    state.streamStore.end(pending.session, exitCode)
    state.streamsTree.refresh()
  }
}

async function setJevToken() {
  const token = await vscode.window.showInputBox({
    prompt: 'Enter the Jev API token (stored securely by VS Code)',
    password: true,
    ignoreFocusOut: true,
    validateInput: value => value.trim() ? undefined : 'A token is required.',
  })
  if (token === undefined) return
  await extensionState.secrets.store(JEV_SECRET_KEY, token.trim())
  extensionState.jevToken = token.trim()
  extensionState.tree.refresh()
  await restartServer()
  vscode.window.showInformationMessage('Jev token stored securely for SysOneScript.')
}

async function clearJevToken() {
  await extensionState.secrets.delete(JEV_SECRET_KEY)
  extensionState.jevToken = undefined
  extensionState.tree.refresh()
  await restartServer()
  vscode.window.showInformationMessage('Stored Jev token cleared. Environment or project .env values remain unchanged.')
}

async function showJevStatus() {
  const configured = Boolean(extensionState.jevToken || process.env.TYPESAFE_API_KEY || configuration().get('server.env.TYPESAFE_API_KEY'))
  vscode.window.showInformationMessage(configured ? 'Jev token is configured for SysOneScript.' : 'Jev token is not configured. Use SysOneScript: Set Jev Token.')
}

function jevStatus() {
  if (extensionState.jevToken) return 'configured in VS Code'
  if (process.env.TYPESAFE_API_KEY || configuration().get('server.env.TYPESAFE_API_KEY')) return 'configured in environment'
  return 'not configured'
}

async function selectIconTheme() {
  await vscode.commands.executeCommand('workbench.action.selectIconTheme')
}

async function openWelcome() {
  await vscode.commands.executeCommand(
    'workbench.action.openWalkthrough',
    'donaldmurillo.sysonescript-vscode#sysonescript.getStarted',
    false,
  )
}

async function getCli() {
  await vscode.env.openExternal(vscode.Uri.parse('https://github.com/DonaldMurillo/system-one-playground#install-the-standalone-cli'))
}

function readCommandVersion(command, args) {
  return new Promise(resolve => {
    let output = ''
    let settled = false
    const child = spawn(command, args, { env: process.env, windowsHide: true })
    const finish = value => {
      if (settled) return
      settled = true
      resolve(value)
    }
    child.stdout.on('data', chunk => { output += chunk })
    child.on('error', () => finish(undefined))
    child.on('close', code => finish(code === 0 ? parseVersionLine(output) : undefined))
  })
}

async function refreshCliVersions(notify = false) {
  const bundled = await readCommandVersion(bundledServerCommand(extensionState.extensionPath), ['version'])
  const external = await readCommandVersion(process.platform === 'win32' ? 'sysone.exe' : 'sysone', ['version'])
  extensionState.cliVersions = { extension: extensionState.extensionVersion, bundled, external }
  extensionState.tree.refresh()
  if (!notify || !external || !bundled || compareVersions(external, bundled) === 0 || extensionState.versionWarningShown) return
  extensionState.versionWarningShown = true
  const action = compareVersions(external, bundled) < 0 ? 'Update CLI' : 'Check Extension Updates'
  const selected = await vscode.window.showWarningMessage(`SysOneScript versions are out of sync: VS Code runtime ${bundled}, terminal CLI ${external}.`, action)
  if (selected === 'Update CLI') await updateCli()
  if (selected === 'Check Extension Updates') await vscode.commands.executeCommand('workbench.extensions.action.checkForUpdates')
}

async function updateCli() {
  await refreshCliVersions(false)
  if (!extensionState.cliVersions.external) {
    const selected = await vscode.window.showInformationMessage('The standalone SysOneScript CLI is not installed on PATH.', 'Install CLI')
    if (selected === 'Install CLI') await getCli()
    return
  }
  const comparison = compareVersions(extensionState.cliVersions.external, extensionState.cliVersions.bundled)
  if (comparison > 0) {
    const selected = await vscode.window.showWarningMessage(`The terminal CLI (${extensionState.cliVersions.external}) is newer than the VS Code runtime (${extensionState.cliVersions.bundled}).`, 'Check Extension Updates')
    if (selected === 'Check Extension Updates') await vscode.commands.executeCommand('workbench.extensions.action.checkForUpdates')
    return
  }
  if (comparison === 0) {
    vscode.window.showInformationMessage(`Terminal CLI ${extensionState.cliVersions.external} is already current with VS Code runtime ${extensionState.cliVersions.bundled}.`)
    return
  }
  const terminal = vscode.window.createTerminal({ name: 'SysOneScript Update', cwd: workspaceRoot() })
  terminal.show()
  terminal.sendText('sysone update', true)
}

async function runHelper(helper, resource) {
	if (!requireTrustedWorkspace()) return
  const root = projectFor(resource)
  if (!root || !helper) return
	if (!await saveWorkspace()) return vscode.window.showWarningMessage('Helper canceled because the workspace could not be saved.')
  const cwd = helper.cwd ? path.resolve(root, helper.cwd) : root
  const builtins = new Set(['run', 'check', 'build', 'fmt', 'explain', 'config', 'vocabulary'])
  if (builtins.has(helper.command)) runInTerminal([helper.command, ...helper.args], cwd, helper.name)
  else runInTerminal(helper.args, cwd, helper.name, helper.command)
}

async function selectExternalModule(module, root) {
  root = root || projectFor(vscode.window.activeTextEditor?.document.uri) || workspaceRoot()
  if (!root) return {}
  if (module) return { module, root }
  const modules = readExternalModules(root)
  const selected = await vscode.window.showQuickPick(modules.map(item => ({ label: item.path, description: path.relative(root, item.definition), module: item })), { placeHolder: 'Choose an external module' })
  return { module: selected?.module, root }
}

async function moduleCheck(module, root) {
  if (!requireTrustedWorkspace()) return
  ;({ module, root } = await selectExternalModule(module, root))
  if (module) runInTerminal(['module','check',path.relative(root,module.definition)],root,`check ${module.path}`)
}
async function moduleDoctor(module, root) {
  if (!requireTrustedWorkspace()) return
  ;({ module, root } = await selectExternalModule(module, root))
  if (module) runInTerminal(['module','doctor',module.path],root,`doctor ${module.path}`)
}
async function moduleOpen(module, root) {
  ;({ module } = await selectExternalModule(module, root))
  if (module) await vscode.window.showTextDocument(await vscode.workspace.openTextDocument(module.definition))
}

class SysOneScriptItem extends vscode.TreeItem {
  constructor(label, collapsibleState, kind, resource, command, icon, description) {
    super(label, collapsibleState)
    this.kind = kind
    this.resource = resource
    this.contextValue = kind
    if (command) this.command = command
    if (icon) this.iconPath = new vscode.ThemeIcon(icon)
    if (description) this.description = description
  }
}

class SysOneScriptTreeProvider {
  constructor() { this.changed = new vscode.EventEmitter(); this.onDidChangeTreeData = this.changed.event }
  refresh() { this.changed.fire() }
  getTreeItem(element) { return element }
	getChildren(element) {
    const root = element?.resource ? projectFor(element.resource) : panelProjectRoot()
    if (!root) return [new SysOneScriptItem('Welcome & setup', vscode.TreeItemCollapsibleState.None, 'projectAction', undefined, { command: 'sysonescript.openWelcome', title: 'Open SysOneScript Welcome' }, 'sparkle')]
		if (!element) {
			const items = [
        new SysOneScriptItem(`Project · ${path.basename(root)}`, vscode.TreeItemCollapsibleState.None, 'projectStatus', root, undefined, 'rocket', `${entrypointDescription(root)} · ${root}`),
        new SysOneScriptItem('Refresh project', vscode.TreeItemCollapsibleState.None, 'projectAction', root, { command: 'sysonescript.refresh', title: 'Refresh Project' }, 'refresh'),
        new SysOneScriptItem('Welcome & setup', vscode.TreeItemCollapsibleState.None, 'projectAction', root, { command: 'sysonescript.openWelcome', title: 'Open SysOneScript Welcome' }, 'sparkle'),
			]
			if (!vscode.workspace.isTrusted) {
				items.push(new SysOneScriptItem('Trust workspace to enable project actions', vscode.TreeItemCollapsibleState.None, 'projectStatus', root, undefined, 'lock'))
				return items
			}
      const appendAction = (action, label, command, icon) => {
        const state = extensionState.panelRuns.get(action)
        items.push(new SysOneScriptItem(label, vscode.TreeItemCollapsibleState.None, 'projectAction', root, { command, title: label, arguments: [root] }, icon, state?.label))
      }
      appendAction('run', 'Run project', 'sysonescript.runProject', 'play')
      if (extensionState.processes.size > 0 || extensionState.debugSessions.size > 0) {
        items.push(new SysOneScriptItem('Stop SOS', vscode.TreeItemCollapsibleState.None, 'projectAction', root, { command: 'sysonescript.stop', title: 'Stop SOS' }, 'debug-stop'))
      }
      appendAction('check', 'Check project', 'sysonescript.checkProject', 'check-all')
      appendAction('build', 'Build project', 'sysonescript.buildProject', 'package')
      appendAction('debug', 'Debug project', 'sysonescript.debugProject', 'debug-alt')
      items.push(
        new SysOneScriptItem('Show run output', vscode.TreeItemCollapsibleState.None, 'projectAction', root, { command: 'sysonescript.showRunOutput', title: 'Show SysOneScript Run Output' }, 'output'),
        new SysOneScriptItem('Set Jev token', vscode.TreeItemCollapsibleState.None, 'jevStatus', root, { command: 'sysonescript.setJevToken', title: 'Set Jev Token' }, 'key', jevStatus()),
        new SysOneScriptItem('Get standalone CLI', vscode.TreeItemCollapsibleState.None, 'projectAction', root, { command: 'sysonescript.getCli', title: 'Get Standalone CLI' }, 'terminal'),
      )
      const versions = extensionState.cliVersions
      if (versions?.external && versions?.bundled) {
        const mismatch = compareVersions(versions.external, versions.bundled)
        items.push(new SysOneScriptItem(mismatch < 0 ? 'Update standalone CLI' : 'CLI version status', vscode.TreeItemCollapsibleState.None, 'projectAction', root, { command: 'sysonescript.updateCli', title: 'Update Standalone CLI' }, mismatch === 0 ? 'pass-filled' : 'warning', `VS Code ${versions.bundled} · terminal ${versions.external}${mismatch === 0 ? '' : ' · out of sync'}`))
      } else if (versions) {
        items.push(new SysOneScriptItem('CLI version status', vscode.TreeItemCollapsibleState.None, 'projectAction', root, { command: 'sysonescript.getCli', title: 'Get Standalone CLI' }, 'info', `VS Code ${versions.bundled || versions.extension} · terminal CLI not found`))
      }
      if (extensionState.jevToken) items.push(new SysOneScriptItem('Clear Jev token', vscode.TreeItemCollapsibleState.None, 'jevStatus', root, { command: 'sysonescript.clearJevToken', title: 'Clear Jev Token' }, 'trash'))
		const helpers = vscode.workspace.isTrusted ? readHelpers(root) : []
		let modules = [], moduleDiscoveryError
		try { modules = readExternalModules(root) } catch (error) { moduleDiscoveryError = error }
		if (moduleDiscoveryError) items.push(new SysOneScriptItem('External modules unavailable', vscode.TreeItemCollapsibleState.None, 'projectStatus', root, undefined, 'error', moduleDiscoveryError.message))
		if (modules.length) items.push(new SysOneScriptItem('External modules', vscode.TreeItemCollapsibleState.Expanded, 'externalModules', root, undefined, 'extensions'))
      if (helpers.length) items.push(new SysOneScriptItem('Helpers & generators', vscode.TreeItemCollapsibleState.Expanded, 'helpers', root, undefined, 'tools'))
      return items
    }
    if (element.kind === 'helpers') return readHelpers(root).map(helper => new SysOneScriptItem(helper.name, vscode.TreeItemCollapsibleState.None, 'helper', root, { command: 'sysonescript.runHelper', title: helper.description || helper.name, arguments: [helper, root] }, 'play-circle'))
		if (element.kind === 'externalModules') return readExternalModules(root).map(module => new SysOneScriptItem(module.path, vscode.TreeItemCollapsibleState.Collapsed, 'externalModule', root, undefined, 'plug', path.relative(root,module.definition)))
		if (element.kind === 'externalModule') {
			const module = readExternalModules(root).find(item => item.path === element.label)
			if (!module) return []
			return [
				new SysOneScriptItem('Open definition', vscode.TreeItemCollapsibleState.None, 'externalModuleAction', root, {command:'sysonescript.moduleOpen',title:'Open Module Definition',arguments:[module]}, 'go-to-file'),
				new SysOneScriptItem('Check definition', vscode.TreeItemCollapsibleState.None, 'externalModuleAction', root, {command:'sysonescript.moduleCheck',title:'Check Module',arguments:[module,root]}, 'check'),
				new SysOneScriptItem('Diagnose runtime', vscode.TreeItemCollapsibleState.None, 'externalModuleAction', root, {command:'sysonescript.moduleDoctor',title:'Diagnose Module',arguments:[module,root]}, 'pulse'),
			]
		}
    return []
  }
}

class StreamsTreeProvider {
  constructor() { this.changed = new vscode.EventEmitter(); this.onDidChangeTreeData = this.changed.event }
  refresh() { this.changed.fire() }
  getTreeItem(element) { return element }
  getChildren(element) {
    const state = extensionState
    if (element && element.kind !== 'streamSession') return []
    if (!element && !vscode.workspace.workspaceFolders?.length) return [this.message('Open a folder to see SysOneScript streams', 'info')]
    if (!element && !vscode.workspace.isTrusted) return [this.message('Trust the workspace to run and inspect streams', 'lock')]
    const sessions = state.streamStore.activeSessions()
    if (!element) {
      const actions = [
        new SysOneScriptItem('Refresh streams', vscode.TreeItemCollapsibleState.None, 'streamAction', undefined, {command:'sysonescript.refreshStreams', title:'Refresh Streams'}, 'refresh'),
        new SysOneScriptItem('Show lifecycle log', vscode.TreeItemCollapsibleState.None, 'streamAction', undefined, {command:'sysonescript.showStreamsOutput', title:'Show Stream Lifecycle'}, 'output'),
      ]
      if (state.streamStore.hasFinished()) {
        actions.push(new SysOneScriptItem('Clear finished streams', vscode.TreeItemCollapsibleState.None, 'streamAction', undefined, {command:'sysonescript.clearFinishedStreams', title:'Clear Finished Streams'}, 'clear-all'))
      }
      if (!sessions.length) return [...actions, this.message('No active streams', 'circle-slash', 'Run or debug a project to watch streams live')]
      if (sessions.length === 1) return [...actions, ...this.streamItems(sessions[0])]
      return [...actions, ...sessions.map(session => {
        const item = new SysOneScriptItem(session.label || session.session, vscode.TreeItemCollapsibleState.Expanded, 'streamSession', session.root, undefined, 'pulse', path.basename(session.root || ''))
        item.session = session.session
        return item
      })]
    }
    const session = sessions.find(item => item.session === element.session)
    if (!session) return []
    return this.streamItems(session)
  }
  streamItems(session) {
    const streams = [...session.streams.values()]
    if (!streams.length) return [this.message(session.dismissedStreams.size ? 'Finished streams cleared' : 'No streams opened yet', 'circle-outline', session.label)]
    return streams.map(stream => {
      const icons = {open:'pulse', reading:'pulse', stopping:'loading~spin', stopped:'debug-stop', cancelled:'debug-stop', completed:'pass-filled', closed:'close', failed:'error', unknown:'warning'}
      const origin = stream.line > 0 ? ` · line ${stream.line}` : ''
      const timing = timeSummary(stream)
      const item = new SysOneScriptItem(stream.binding || stream.id, vscode.TreeItemCollapsibleState.None, 'stream', session.root, undefined, icons[stream.state] || 'question', timing ? `${stream.state} · ${timing}` : `${stream.state} · ${stream.itemsReceived || 0} items · ${stream.itemType || 'unknown'}${origin} · ${stream.producer || ''}`)
      item.stream = {...stream, session:session.session}
      const terminal = ['completed', 'failed', 'stopped'].includes(stream.state)
      item.tooltip = new vscode.MarkdownString(`**${stream.binding || stream.id}**\n\n${stream.producer || 'unknown producer'} · stream of ${stream.itemType || 'unknown'}${origin}\n\n${stream.itemsReceived || 0} received · ${stream.itemsBuffered || 0} buffered · ${stream.creditAvailable || 0} credit${timing ? `\n\n${timing}` : ''}${terminal && stream.reason ? `\n\n${stream.reason}` : ''}`)
      if (session.file && stream.line > 0) item.command = {command:'vscode.open', title:'Reveal stream', arguments:[vscode.Uri.file(session.file), {selection:new vscode.Range(stream.line-1, 0, stream.line-1, 0)}]}
      return item
    })
  }
  message(label, icon, description) { return new SysOneScriptItem(label, vscode.TreeItemCollapsibleState.None, 'streamStatus', undefined, undefined, icon, description) }
}

async function stopStream(item) {
  const stream = item?.stream || item
  if (!stream?.session || !stream?.id || !canStopStream(stream)) return
  try {
    await extensionState.streamsServer.request(stream.session, 'stream.stop', stream.id)
    await refreshStreams(stream.session)
  } catch (error) {
    vscode.window.showWarningMessage(`SysOneScript could not stop the stream: ${error.message}`)
  }
}

async function refreshStreams(session) {
	if (extensionState.streamRefreshActive) return
  const sessions = session ? [session] : extensionState.streamStore.activeSessions().map(item => item.session)
  if (sessions.length === 0) { extensionState.streamsTree.refresh(); return }
	extensionState.streamRefreshActive = true
  try {
	await Promise.allSettled(sessions.map(async key => {
	  const response = await extensionState.streamsServer.request(key, 'streams.snapshot')
	  extensionState.streamStore.replace(key, response.streams || [])
	}))
	extensionState.streamsTree.refresh()
  } finally { extensionState.streamRefreshActive = false }
}

function showStreamsOutput() { extensionState.streamsOutput.show(true) }

function clearFinishedStreams() {
  extensionState.streamStore.clearFinished()
  extensionState.streamsTree.refresh()
}

function initializeParams() {
  const root = workspaceRoot()
  const rootUri = root ? vscode.Uri.file(root).toString() : null
  const folders = (vscode.workspace.workspaceFolders || []).map(folder => ({
    uri: folder.uri.toString(),
    name: folder.name,
  }))
  return {
    processId: process.pid,
    clientInfo: { name: 'SysOneScript VS Code extension' },
    rootUri,
    rootPath: root || null,
    workspaceFolders: folders.length ? folders : null,
    initializationOptions: { workspacePath: root || '' },
    capabilities: {
      workspace: { workspaceFolders: true },
      general: { positionEncodings: ['utf-16'] },
      textDocument: {
        completion: { completionItem: { snippetSupport: false } },
        publishDiagnostics: {},
        synchronization: { dynamicRegistration: false, willSave: false, didSave: false, willSaveWaitUntil: false },
      },
    },
    trace: 'off',
  }
}

function traceMessage(output, direction, message) {
  const level = configuration().get('trace.server', 'off')
  if (level === 'off') return
  if (level === 'messages') {
    output.appendLine(`${direction === 'client' ? '-->' : '<--'} ${message.method || (message.error ? 'response error' : 'response')}`)
    return
  }
  output.appendLine(`${direction === 'client' ? '-->' : '<--'} ${JSON.stringify(message)}`)
}

function clearDiagnostics() {
  extensionState?.diagnostics.clear()
}

function publishDiagnostics(params) {
  if (!params?.uri) return
  const diagnostics = (params.diagnostics || []).map(item => {
    const diagnostic = new vscode.Diagnostic(
      range(item.range),
      item.message || '',
      { 1: vscode.DiagnosticSeverity.Error, 2: vscode.DiagnosticSeverity.Warning, 3: vscode.DiagnosticSeverity.Information, 4: vscode.DiagnosticSeverity.Hint }[item.severity] || vscode.DiagnosticSeverity.Error,
    )
    diagnostic.source = item.source || 'sos'
    if (item.code !== undefined) diagnostic.code = item.code
    return diagnostic
  })
  extensionState.diagnostics.set(uri(params.uri), diagnostics)
}

function startServer() {
  const state = extensionState
  if (!state || state.disposed) return Promise.resolve()
  state.serverStartsPending++
  const start = state.serverStart.catch(() => {}).then(() => startServerNow(state))
  state.serverStart = start.finally(() => { state.serverStartsPending-- })
  return state.serverStart
}

async function startServerNow(state) {
  if (state.tokenReady) await state.tokenReady
  if (state.disposed || extensionState !== state) return
  const generation = ++state.serverGeneration
  const previous = state.client
  if (previous) await previous.stop()
  if (state.disposed || extensionState !== state || generation !== state.serverGeneration) return
  clearDiagnostics()

  const output = state.output
  const configuredArgs = configuration().get('server.args', ['lsp'])
  const configuredCommand = configuration().get('server.command', '')
  const client = new LspClient({
    command: configuredCommand || bundledServerCommand(state.extensionPath),
    args: Array.isArray(configuredArgs) ? configuredArgs : ['lsp'],
    cwd: serverCwd(),
    env: serverEnvironment(),
    onNotification(method, params) {
      if (method === 'textDocument/publishDiagnostics') publishDiagnostics(params)
      else if (method === 'window/logMessage' || method === 'window/showMessage') {
        if (params?.message) output.appendLine(`[${method}] ${params.message}`)
      }
    },
    onStderr(text) {
      output.append(text)
    },
    onExit(code, signal) {
      if (extensionState?.client === client && code !== 0) {
        output.appendLine(`SysOneScript language server exited with code ${code ?? 'unknown'}${signal ? ` (${signal})` : ''}`)
      }
    },
    onTrace(direction, message) {
      traceMessage(output, direction, message)
    },
  })
  const ready = client.start(initializeParams())
  state.client = client
  state.ready = ready
  state.opened = new Set()
  state.semanticAnalyses.clear()
  state.semanticLensEmitter?.fire()

  ready.then(() => {
    for (const document of vscode.workspace.textDocuments) syncDocument(document)
  }).catch(error => {
    if (extensionState?.client !== client) return
    state.client = null
    state.ready = null
    output.appendLine(`Unable to start SysOneScript language server: ${error.message}`)
    vscode.window.showErrorMessage(`SysOneScript language server could not start: ${error.message}`)
  })
  return ready
}

function syncDocument(document) {
  const state = extensionState
  if (!state?.client || !isSysOneScript(document) || !state.client.initialized) return
  const documentUri = document.uri.toString()
  state.client.notify('textDocument/didOpen', {
    textDocument: {
      uri: documentUri,
      languageId: LANGUAGE_ID,
      version: document.version,
      text: document.getText(),
    },
  })
  state.opened.add(documentUri)
}

async function ensureDocument(document) {
  if (!isSysOneScript(document)) return false
  const state = extensionState
  if (!state) return false
  await waitForServer(state)
  await state.ready
  if (!state.opened.has(document.uri.toString())) syncDocument(document)
  return true
}

async function waitForServer(state) {
  if (!state.ready && state.serverStartsPending === 0 && !state.disposed) await startServer()
  while (state.serverStartsPending > 0 && !state.disposed) await state.serverStart
}

async function request(method, params) {
  const state = extensionState
  if (!state || state.disposed) return undefined
  await waitForServer(state)
  await state.ready
  if (!state.client || state.disposed || extensionState !== state) return undefined
  return state.client.request(method, params)
}

async function requestForDocument(document, method, params, token) {
	const state = extensionState
	if (!state || state.disposed) return undefined
	await waitForServer(state)
	if (state.disposed || extensionState !== state) return undefined
	const version = document.version
	const generation = state.serverGeneration
	const client = state.client
	let result
	try {
		result = await request(method, params)
	} catch (error) {
		if (extensionState !== state || state.disposed || state.serverGeneration !== generation || state.client !== client) return undefined
		throw error
	}
	if (token?.isCancellationRequested || document.version !== version || extensionState !== state || state.disposed || state.serverGeneration !== generation || state.client !== client) return undefined
	return result
}

function registerDocumentSync(context) {
  context.subscriptions.push(vscode.workspace.onDidOpenTextDocument(document => {
    const state = extensionState
    if (!state || !isSysOneScript(document)) return
    withReadyServer(state, () => syncDocument(document))
  }))
  context.subscriptions.push(vscode.workspace.onDidChangeTextDocument(event => {
    const state = extensionState
    if (!state || !isSysOneScript(event.document)) return
    state.semanticAnalyses.delete(event.document.uri.toString())
    state.semanticLensEmitter?.fire()
    withReadyServer(state, () => {
      if (!state.opened.has(event.document.uri.toString())) syncDocument(event.document)
      else state.client.notify('textDocument/didChange', {
        textDocument: { uri: event.document.uri.toString(), version: event.document.version },
        contentChanges: [{ text: event.document.getText() }],
      })
    })
  }))
  context.subscriptions.push(vscode.workspace.onDidCloseTextDocument(document => {
    const state = extensionState
    if (!state || !isSysOneScript(document)) return
    const documentUri = document.uri.toString()
    if (!state.opened.delete(documentUri)) return
    withReadyServer(state, () => state.client.notify('textDocument/didClose', { textDocument: { uri: documentUri } }))
  }))
}

function withReadyServer(state, action) {
  waitForServer(state).then(() => state.ready).then(() => {
    if (!state.disposed && extensionState === state && state.client?.initialized) action()
  }).catch(() => {})
}

function registerLanguageProviders(context) {
  context.subscriptions.push(vscode.languages.registerCompletionItemProvider(DOCUMENT_SELECTOR, {
    async provideCompletionItems(document, position) {
      if (!await ensureDocument(document)) return undefined
		const result = await requestForDocument(document, 'textDocument/completion', {
        textDocument: { uri: document.uri.toString() },
        position: { line: position.line, character: position.character },
      })
      const items = Array.isArray(result) ? result : result?.items || []
      return items.map(raw => {
        const item = new vscode.CompletionItem(raw.label || '', completionKind(raw.kind))
        if (raw.detail) item.detail = raw.detail
        if (raw.documentation) item.documentation = markdown(raw.documentation)
        if (raw.sortText) item.sortText = raw.sortText
        if (raw.filterText) item.filterText = raw.filterText
        if (raw.insertText) item.insertText = raw.insertText
        if (raw.textEdit) item.textEdit = textEdit(raw.textEdit)
        if (raw.additionalTextEdits) item.additionalTextEdits = raw.additionalTextEdits.map(textEdit).filter(Boolean)
        if (raw.command) item.command = command(raw.command)
        return item
      })
    },
  }, ':', ' '))

  context.subscriptions.push(vscode.languages.registerHoverProvider(DOCUMENT_SELECTOR, {
    async provideHover(document, position) {
      if (!await ensureDocument(document)) return undefined
		const result = await requestForDocument(document, 'textDocument/hover', {
        textDocument: { uri: document.uri.toString() },
        position: { line: position.line, character: position.character },
      })
      if (!result?.contents) return undefined
      return new vscode.Hover(markdown(result.contents), range(result.range))
    },
  }))

  context.subscriptions.push(vscode.languages.registerDefinitionProvider(DOCUMENT_SELECTOR, {
    async provideDefinition(document, position) {
      if (!await ensureDocument(document)) return undefined
		const result = await requestForDocument(document, 'textDocument/definition', {
        textDocument: { uri: document.uri.toString() },
        position: { line: position.line, character: position.character },
      })
      const values = Array.isArray(result) ? result : result ? [result] : []
      return values.map(location).filter(Boolean)
    },
  }))

  context.subscriptions.push(vscode.languages.registerDocumentFormattingEditProvider(DOCUMENT_SELECTOR, {
    async provideDocumentFormattingEdits(document) {
      if (!await ensureDocument(document)) return []
		const result = await requestForDocument(document, 'textDocument/formatting', { textDocument: { uri: document.uri.toString() } })
      return (result || []).map(textEdit).filter(Boolean)
    },
  }))

  context.subscriptions.push(vscode.languages.registerFoldingRangeProvider(DOCUMENT_SELECTOR, {
    async provideFoldingRanges(document) {
      if (!await ensureDocument(document)) return []
		const result = await requestForDocument(document, 'textDocument/foldingRange', { textDocument: { uri: document.uri.toString() } })
      return (result || []).map(item => new vscode.FoldingRange(item.startLine, item.endLine, vscode.FoldingRangeKind.Region))
    },
  }))

  const legend = new vscode.SemanticTokensLegend([
    'keyword', 'variable', 'parameter', 'function', 'type', 'namespace', 'string', 'number', 'comment', 'macro', 'enumMember', 'sosOperator',
  ])
  context.subscriptions.push(vscode.languages.registerDocumentSemanticTokensProvider(DOCUMENT_SELECTOR, {
    async provideDocumentSemanticTokens(document) {
      if (!await ensureDocument(document)) return undefined
		const result = await requestForDocument(document, 'textDocument/semanticTokens/full', { textDocument: { uri: document.uri.toString() } })
      const builder = new vscode.SemanticTokensBuilder(legend)
      let line = 0
      let start = 0
      const data = result?.data || []
      for (let i = 0; i + 4 < data.length; i += 5) {
        const deltaLine = data[i]
        line += deltaLine
        start = deltaLine === 0 ? start + data[i + 1] : data[i + 1]
        const tokenType = legend.tokenTypes[data[i + 3]]
        if (tokenType) builder.push(new vscode.Range(line, start, line, start + data[i + 2]), tokenType)
      }
      return builder.build()
    },
  }, legend))

  context.subscriptions.push(vscode.languages.registerInlayHintsProvider(DOCUMENT_SELECTOR, {
    async provideInlayHints(document, hintRange) {
      if (!await ensureDocument(document)) return []
		const result = await requestForDocument(document, 'textDocument/inlayHint', {
        textDocument: { uri: document.uri.toString() },
        range: {
          start: { line: hintRange.start.line, character: hintRange.start.character },
          end: { line: hintRange.end.line, character: hintRange.end.character },
        },
      })
      return (result || []).map(item => {
        const hint = new vscode.InlayHint(position(item.position), item.label || '', vscode.InlayHintKind.Type)
        hint.paddingLeft = true
        return hint
      })
    },
  }))

  const semanticLensEmitter = new vscode.EventEmitter()
  extensionState.semanticLensEmitter = semanticLensEmitter
  context.subscriptions.push(semanticLensEmitter)
  context.subscriptions.push(vscode.languages.registerCodeLensProvider(DOCUMENT_SELECTOR, {
    onDidChangeCodeLenses: semanticLensEmitter.event,
    async provideCodeLenses(document) {
      if (!await ensureDocument(document)) return []
		const result = await requestForDocument(document, 'textDocument/codeLens', { textDocument: { uri: document.uri.toString() } })
      const lenses = (result || []).map(item => new vscode.CodeLens(range(item.range), command(item.command)))
      const analyzed = extensionState.semanticAnalyses.get(document.uri.toString())
      if (analyzed?.version === document.version) {
        for (const decision of analyzed.analysis?.decisions || []) {
          if (!decision.canonical || decision.method === 'criterion' || decision.canonical === decision.source) continue
          const line = decision.line - 1
          lenses.push(new vscode.CodeLens(new vscode.Range(line, 0, line, 0), {
            title: `${decisionLensTitle(decision)} · Make canonical`,
            command: 'sysonescript.canonicalizeLine',
            arguments: [document.uri.toString(), decision.line, decision.source, decision.canonical, analyzed.version],
          }))
        }
      }
      return lenses
    },
  }))

  context.subscriptions.push(vscode.languages.registerCodeActionsProvider(DOCUMENT_SELECTOR, {
    async provideCodeActions(document, actionRange, context) {
      if (!await ensureDocument(document)) return []
		const result = await requestForDocument(document, 'textDocument/codeAction', {
        textDocument: { uri: document.uri.toString() },
        range: {
          start: { line: actionRange.start.line, character: actionRange.start.character },
          end: { line: actionRange.end.line, character: actionRange.end.character },
        },
        context: { diagnostics: context.diagnostics.map(diagnostic => ({
          range: {
            start: { line: diagnostic.range.start.line, character: diagnostic.range.start.character },
            end: { line: diagnostic.range.end.line, character: diagnostic.range.end.character },
          },
          severity: diagnostic.severity,
          message: diagnostic.message,
          source: diagnostic.source,
        })) },
      })
      const actions = (result || []).map(raw => {
        const action = new vscode.CodeAction(raw.title || 'SysOneScript quick fix', vscode.CodeActionKind.QuickFix)
        action.edit = workspaceEdit(raw.edit)
        action.command = command(raw.command)
        return action
      })
      const analyzed = extensionState.semanticAnalyses.get(document.uri.toString())
      const decision = analyzed?.version === document.version
        ? analyzed.analysis?.decisions?.find(item => item.line - 1 === actionRange.start.line && item.canonical && item.method !== 'criterion' && item.canonical !== item.source)
        : undefined
      if (decision) {
        const action = new vscode.CodeAction('Make interpreted line canonical', vscode.CodeActionKind.QuickFix)
        action.command = {command:'sysonescript.canonicalizeLine', title:action.title, arguments:[document.uri.toString(), decision.line, decision.source, decision.canonical, analyzed.version]}
        actions.push(action)
      }
      return actions
    },
  }))
}

async function analyzeActiveDocument() {
  const document = vscode.window.activeTextEditor?.document
  if (!document || !isSysOneScript(document)) {
    vscode.window.showInformationMessage('Open a .sos file before asking SysOneScript to analyze it.')
    return
  }
  const source = document.getText()
  const version = document.version
  const serverGeneration = extensionState.serverGeneration
  try {
    await ensureDocument(document)
    const result = await request('sos/analyze', { textDocument: { uri: document.uri.toString() } })
    if (extensionState.serverGeneration !== serverGeneration || document.version !== version || document.getText() !== source) {
      extensionState.output.appendLine('Analysis result discarded because the document changed while Jev was running.')
      return
    }
    extensionState.semanticAnalyses.set(document.uri.toString(), {version, analysis: result?.analysis, wholeSource:true})
    extensionState.semanticLensEmitter?.fire()
    extensionState.output.appendLine(`Analysis for ${document.uri.fsPath}`)
    extensionState.output.appendLine(JSON.stringify(result, null, 2))
    extensionState.output.show(true)
    vscode.window.showInformationMessage('SysOneScript analysis completed. See the SysOneScript output channel for details.')
  } catch (error) {
    extensionState.output.appendLine(`Analysis failed: ${error.message}`)
    extensionState.output.show(true)
    vscode.window.showErrorMessage(`SysOneScript analysis failed: ${error.message}`)
  }
}

async function canonicalizeAnalyzedLine(uriString, oneBasedLine, source, canonical, analyzedVersion) {
  const document = await vscode.workspace.openTextDocument(vscode.Uri.parse(uriString))
  const editor = await vscode.window.showTextDocument(document)
  const line = oneBasedLine - 1
  if (document.version !== analyzedVersion || line < 0 || line >= document.lineCount || !analyzedLineMatches(document.lineAt(line).text, source)) {
    vscode.window.showWarningMessage('That interpretation is stale. Analyze the document again before making it canonical.')
    return
  }
  const applied = await editor.edit(builder => builder.replace(document.lineAt(line).range, canonical), {undoStopBefore:true, undoStopAfter:true})
  if (!applied) { vscode.window.showErrorMessage('VS Code rejected the canonical edit.'); return }
  extensionState.semanticAnalyses.delete(uriString)
  extensionState.semanticLensEmitter?.fire()
}

async function planActiveDocument() {
  const editor = vscode.window.activeTextEditor
  const document = editor?.document
  if (!document || !isSysOneScript(document)) {
    vscode.window.showInformationMessage('Open a .sos file before asking SysOneScript to plan it.')
    return
  }
  const version = document.version
  try {
    await ensureDocument(document)
    const res = await request('sos/plan', { textDocument: { uri: document.uri.toString() } })
    const plan = res?.plan
    if (!plan) {
      vscode.window.showWarningMessage('SysOneScript planner returned no brief.')
      return
    }
    extensionState.output.appendLine('')
    extensionState.output.appendLine(formatPlanSummary(plan))
    extensionState.output.show(true)

    if (plan.book_nudge?.triggered) {
      const n = plan.book_nudge.suggested_files?.length || plan.book_nudge.job_count || 0
      const choice = await vscode.window.showInformationMessage(
        `Book-style script detected (${plan.book_nudge.job_count} separate jobs). Split into ${n} focused .sos files?`,
        `Split into ${n} files`,
        'Keep single file'
      )
      if (choice === `Split into ${n} files`) {
        await splitBookActiveDocument()
      }
      return
    }

    const qs = actionableQuestions(plan)
    if (!qs.length) {
      const action = await vscode.window.showInformationMessage(
        plan.summary || 'Ready to run locally in 0.0s.',
        'Run File',
        'Inspect Intent Graph'
      )
      if (action === 'Run File') await vscode.commands.executeCommand('sysonescript.runFile')
      else if (action === 'Inspect Intent Graph') await inspectIntentGraphActiveDocument()
      return
    }

    const answers = {}
    for (let i = 0; i < qs.length; i++) {
      const q = qs[i]
      const picked = await vscode.window.showQuickPick(buildQuestionQuickPickItems(q), {
        title: `SysOneScript Plan (${i + 1}/${qs.length}) · ${String(q.dimension || 'plan').toUpperCase()}`,
        placeHolder: q.prompt,
        ignoreFocusOut: true,
      })
      if (!picked) {
        vscode.window.showInformationMessage('SysOneScript planning cancelled.')
        return
      }
      if (picked.value === CUSTOM_ANSWER_VALUE) {
        const custom = await vscode.window.showInputBox({
          title: `Custom Answer · ${String(q.dimension || 'plan').toUpperCase()}`,
          prompt: q.prompt,
          value: q.default || '',
          ignoreFocusOut: true,
        })
        if (!custom || !custom.trim()) {
          vscode.window.showInformationMessage('SysOneScript planning cancelled.')
          return
        }
        answers[q.id] = custom.trim()
      } else {
        answers[q.id] = picked.value
      }
    }

    const appliedRes = await request('sos/planApply', {
      textDocument: { uri: document.uri.toString() },
      answers,
    })
    if (!appliedRes || typeof appliedRes.source !== 'string') {
      vscode.window.showWarningMessage('SysOneScript could not synthesize an updated script.')
      return
    }
    if (document.version !== version) {
      vscode.window.showWarningMessage('The document changed while planning; run Plan again to apply cleanly.')
      return
    }
    const fullRange = new vscode.Range(
      document.positionAt(0),
      document.positionAt(document.getText().length)
    )
    const ok = await editor.edit(builder => builder.replace(fullRange, appliedRes.source), {
      undoStopBefore: true,
      undoStopAfter: true,
    })
    if (!ok) {
      vscode.window.showErrorMessage('VS Code rejected the plan update.')
      return
    }
    extensionState.semanticAnalyses.delete(document.uri.toString())
    extensionState.semanticLensEmitter?.fire()
    if (appliedRes.plan) {
      extensionState.output.appendLine('')
      extensionState.output.appendLine(formatPlanSummary(appliedRes.plan))
    }
    if (appliedRes.plan?.ready_to_run) {
      const next = await vscode.window.showInformationMessage(
        'Plan applied — script is ready to run locally in 0.0s.',
        'Run File',
        'Analyze'
      )
      if (next === 'Run File') await vscode.commands.executeCommand('sysonescript.runFile')
      else if (next === 'Analyze') await analyzeActiveDocument()
    } else {
      vscode.window.showInformationMessage('Plan answers applied to your script.')
    }
  } catch (error) {
    extensionState.output.appendLine(`Plan failed: ${error.message}`)
    extensionState.output.show(true)
    vscode.window.showErrorMessage(`SysOneScript plan failed: ${error.message}`)
  }
}

async function splitBookActiveDocument() {
  const document = vscode.window.activeTextEditor?.document
  if (!document || !isSysOneScript(document)) {
    vscode.window.showInformationMessage('Open a .sos file before splitting it.')
    return
  }
  try {
    await ensureDocument(document)
    const res = await request('sos/planSplit', { textDocument: { uri: document.uri.toString() } })
    const files = Array.isArray(res?.files) ? res.files : []
    const fullPaths = Array.isArray(res?.fullPaths) ? res.fullPaths : []
    extensionState.output.appendLine(`Split into ${files.length} files: ${files.join(', ')}`)
    extensionState.output.show(true)
    extensionState.tree?.refresh()
    if (fullPaths.length > 0) {
      const firstDoc = await vscode.workspace.openTextDocument(vscode.Uri.file(fullPaths[0]))
      await vscode.window.showTextDocument(firstDoc, { preview: false })
    }
    vscode.window.showInformationMessage(`Created ${files.length} focused files: ${files.join(', ')}`)
  } catch (error) {
    extensionState.output.appendLine(`Split failed: ${error.message}`)
    extensionState.output.show(true)
    vscode.window.showErrorMessage(`SysOneScript split failed: ${error.message}`)
  }
}

async function inspectIntentGraphActiveDocument() {
  const document = vscode.window.activeTextEditor?.document
  if (!document || !isSysOneScript(document)) {
    vscode.window.showInformationMessage('Open a .sos file before inspecting its Intent Graph.')
    return
  }
  try {
    await ensureDocument(document)
    const [graphRes, planRes] = await Promise.all([
      request('sos/intentGraph', { textDocument: { uri: document.uri.toString() } }),
      request('sos/plan', { textDocument: { uri: document.uri.toString() } }).catch(() => null),
    ])
    extensionState.output.appendLine('')
    extensionState.output.appendLine(formatIntentGraphReport(graphRes, planRes?.plan))
    extensionState.output.show(true)
  } catch (error) {
    extensionState.output.appendLine(`Intent Graph failed: ${error.message}`)
    extensionState.output.show(true)
    vscode.window.showErrorMessage(`SysOneScript Intent Graph failed: ${error.message}`)
  }
}

async function dryRunFile(resource) {
  if (!requireTrustedWorkspace()) return
  const file = fileFor(resource) || fileFor(vscode.window.activeTextEditor?.document.uri)
  if (!file || !isSysOneScript({ fileName: file, languageId: LANGUAGE_ID })) {
    vscode.window.showInformationMessage('Choose a .sos file to dry-run.')
    return
  }
  const root = projectFor(file)
  if (!root) {
    vscode.window.showErrorMessage('Open a SysOneScript project folder first.')
    return
  }
  if (!await saveWorkspace()) {
    vscode.window.showWarningMessage('Dry-run canceled because the workspace could not be saved.')
    return
  }
  const scriptArgs = await promptScriptArguments(file, 'Dry-Run')
  if (scriptArgs === undefined) return
  const rel = relativeScript(root, file)
  runPanelProcess('dry-run', buildDryRunArgs(rel, scriptArgs), root, `Dry-Run ${rel}`)
}

async function runWithSafetyFlags(resource, flags, label) {
  if (!requireTrustedWorkspace()) return
  const file = fileFor(resource) || fileFor(vscode.window.activeTextEditor?.document.uri)
  if (!file || !isSysOneScript({ fileName: file, languageId: LANGUAGE_ID })) {
    vscode.window.showInformationMessage(`Choose a .sos file for ${label}.`)
    return
  }
  const root = projectFor(file)
  if (!root) {
    vscode.window.showErrorMessage('Open a SysOneScript project folder first.')
    return
  }
  if (!await saveWorkspace()) {
    vscode.window.showWarningMessage(`${label} canceled because the workspace could not be saved.`)
    return
  }
  const scriptArgs = await promptScriptArguments(file, label)
  if (scriptArgs === undefined) return
  const rel = relativeScript(root, file)
  const args = ['run', ...flags, rel]
  if (Array.isArray(scriptArgs) && scriptArgs.length) args.push('--', ...scriptArgs)
  runPanelProcess('run', args, root, `${label} ${rel}`)
}

async function preflightFile(resource) {
  return runWithSafetyFlags(resource, ['--preflight'], 'Pre-Flight Diff')
}

async function runReadOnlyFile(resource) {
  return runWithSafetyFlags(resource, ['--read-only'], 'Read-Only Run')
}

async function runAutoSnapshotFile(resource) {
  return runWithSafetyFlags(resource, ['--auto-snapshot'], 'Auto-Snapshot Run')
}

async function traceActiveDocument(resource) {
  if (!requireTrustedWorkspace()) return
  const file = fileFor(resource) || fileFor(vscode.window.activeTextEditor?.document.uri)
  if (!file || !isSysOneScript({ fileName: file, languageId: LANGUAGE_ID })) {
    vscode.window.showInformationMessage('Open a .sos file to inspect its execution row timeline.')
    return
  }
  const root = projectFor(file)
  if (!root) {
    vscode.window.showErrorMessage('Open a SysOneScript project folder first.')
    return
  }
  if (!await saveWorkspace()) return
  const rel = relativeScript(root, file)
  try {
    const out = await captureRunner(['trace', rel], root)
    extensionState.output.clear()
    extensionState.output.appendLine(`SysOneScript Execution Timeline · ${rel}`)
    extensionState.output.appendLine('')
    extensionState.output.appendLine(out)
    extensionState.output.show(true)
  } catch (error) {
    vscode.window.showErrorMessage(`SysOneScript trace failed: ${error.message}`)
  }
}

async function rollbackLatestSnapshot(resource) {
  if (!requireTrustedWorkspace()) return
  const root = resourcePath(resource) ? projectFor(resource) : panelProjectRoot()
  if (!root) {
    vscode.window.showErrorMessage('Open a SysOneScript project folder first.')
    return
  }
  const choice = await vscode.window.showWarningMessage(
    'Rollback the latest local SysOneScript snapshot (restores overwritten files and deletes newly created outputs)?',
    'Rollback',
    'Cancel'
  )
  if (choice !== 'Rollback') return
  try {
    const out = await captureRunner(['rollback', 'latest'], root)
    extensionState.output.clear()
    extensionState.output.appendLine(out)
    extensionState.output.show(true)
    vscode.window.showInformationMessage('Rolled back latest SysOneScript snapshot.')
  } catch (error) {
    vscode.window.showErrorMessage(`Rollback failed: ${error.message}`)
  }
}

async function scaffoldRecipeModule(resource) {
  if (!requireTrustedWorkspace()) return
  const root = resourcePath(resource) ? projectFor(resource) : panelProjectRoot()
  if (!root) {
    vscode.window.showErrorMessage('Open a SysOneScript project folder first.')
    return
  }
  const pkg = await vscode.window.showInputBox({ prompt: 'Local package folder name', placeHolder: 'e.g. billing', ignoreFocusOut: true })
  if (!pkg || !/^[A-Za-z_][A-Za-z0-9_]*$/.test(pkg.trim())) return
  const action = await vscode.window.showInputBox({ prompt: 'Exported recipe action name', placeHolder: 'e.g. clean_invoices', ignoreFocusOut: true })
  if (!action || !/^[A-Za-z_][A-Za-z0-9_]*$/.test(action.trim())) return
  const pkgDir = path.join(root, pkg.trim())
  const modFile = path.join(pkgDir, `${pkg.trim()}.sos`)
  fs.mkdirSync(pkgDir, { recursive: true })
  fs.writeFileSync(modFile, `package ${pkg.trim()}\nexport ${action.trim()}\n\nto ${action.trim()} with file_path:\n  read file_path as csv called rows\n  return rows\n`, 'utf8')
  const doc = await vscode.workspace.openTextDocument(vscode.Uri.file(modFile))
  await vscode.window.showTextDocument(doc)
  vscode.window.showInformationMessage(`Scaffolded reusable recipe module ./${pkg.trim()}/${pkg.trim()}.sos`)
}

async function showDaemonStatus(resource) {
  if (!requireTrustedWorkspace()) return
  const root = resourcePath(resource) ? projectFor(resource) : panelProjectRoot()
  if (!root) {
    vscode.window.showErrorMessage('Open a SysOneScript project folder first.')
    return
  }
  try {
    const jobs = await captureRunner(['daemon', 'list'], root)
    const hist = await captureRunner(['daemon', 'history', '--limit', '10'], root)
    const alerts = await captureRunner(['daemon', 'alerts', '--limit', '10'], root)
    extensionState.output.clear()
    extensionState.output.appendLine('=== SysOneScript Local Daemon Jobs ===')
    extensionState.output.appendLine(jobs)
    extensionState.output.appendLine('=== Recent History ===')
    extensionState.output.appendLine(hist)
    extensionState.output.appendLine('=== Alerts ===')
    extensionState.output.appendLine(alerts)
    extensionState.output.show(true)
  } catch (error) {
    vscode.window.showErrorMessage(`Daemon status failed: ${error.message}`)
  }
}

async function listCatalogTables(resource) {
  if (!requireTrustedWorkspace()) return
  const root = resourcePath(resource) ? projectFor(resource) : panelProjectRoot()
  if (!root) {
    vscode.window.showErrorMessage('Open a SysOneScript project folder first.')
    return
  }
  try {
    const out = await captureRunner(['catalog', 'list'], root)
    extensionState.output.clear()
    extensionState.output.appendLine('=== SysOneScript Local Table Catalog ===')
    extensionState.output.appendLine(out)
    extensionState.output.show(true)
  } catch (error) {
    vscode.window.showErrorMessage(`Catalog list failed: ${error.message}`)
  }
}

async function inspectCatalogTable(resource) {
  if (!requireTrustedWorkspace()) return
  const root = resourcePath(resource) ? projectFor(resource) : panelProjectRoot()
  if (!root) {
    vscode.window.showErrorMessage('Open a SysOneScript project folder first.')
    return
  }
  const table = await vscode.window.showInputBox({
    prompt: 'Local catalog table name to inspect',
    placeHolder: 'e.g. vendors',
    ignoreFocusOut: true,
  })
  if (!table || !table.trim()) return
  try {
    const out = await captureRunner(['catalog', 'inspect', table.trim(), '--limit', '20'], root)
    extensionState.output.clear()
    extensionState.output.appendLine(`=== Catalog Table: ${table.trim()} ===`)
    extensionState.output.appendLine(out)
    extensionState.output.show(true)
  } catch (error) {
    vscode.window.showErrorMessage(`Catalog inspect failed: ${error.message}`)
  }
}

async function refineActiveDocument(resource) {
  if (!requireTrustedWorkspace()) return
  const file = fileFor(resource) || fileFor(vscode.window.activeTextEditor?.document.uri)
  if (!file || !isSysOneScript({ fileName: file, languageId: LANGUAGE_ID })) {
    vscode.window.showInformationMessage('Open a .sos file to refine in plain English.')
    return
  }
  const root = projectFor(file)
  if (!root) {
    vscode.window.showErrorMessage('Open a SysOneScript project folder first.')
    return
  }
  const instruction = await vscode.window.showInputBox({
    prompt: 'Describe how to refine this script in plain English',
    placeHolder: 'e.g. also sort by amount descending, keep top 10, save to report.xlsx',
    ignoreFocusOut: true,
    validateInput: value => value.trim() ? undefined : 'Enter a refinement instruction.',
  })
  if (!instruction) return
  if (!await saveWorkspace()) {
    vscode.window.showWarningMessage('Refine canceled because the workspace could not be saved.')
    return
  }
  const rel = relativeScript(root, file)
  try {
    const preview = await captureRunner(buildRefineArgs(rel, instruction, { apply: false }), root)
    extensionState.output.clear()
    extensionState.output.appendLine(`SysOneScript Refine Preview · ${rel}`)
    extensionState.output.appendLine(`Instruction: ${instruction}`)
    extensionState.output.appendLine('')
    extensionState.output.appendLine(preview)
    extensionState.output.show(true)
    const choice = await vscode.window.showInformationMessage(
      `Previewed refinement for ${rel}. Apply changes to file?`,
      'Apply',
      'Apply & Dry-Run',
      'Cancel'
    )
    if (choice !== 'Apply' && choice !== 'Apply & Dry-Run') return
    const applied = await captureRunner(
      buildRefineArgs(rel, instruction, { apply: true, dryRun: choice === 'Apply & Dry-Run' }),
      root
    )
    extensionState.output.appendLine('')
    extensionState.output.appendLine(applied)
    extensionState.output.show(true)
    extensionState.semanticAnalyses.delete(vscode.Uri.file(file).toString())
    extensionState.semanticLensEmitter?.fire()
    vscode.window.showInformationMessage(`Refined ${rel}.`)
  } catch (error) {
    extensionState.output.appendLine(`Refine failed: ${error.message}`)
    extensionState.output.show(true)
    vscode.window.showErrorMessage(`SysOneScript refine failed: ${error.message}`)
  }
}

async function importOpenAPIConnector(resource) {
  if (!requireTrustedWorkspace()) return
  const root = resourcePath(resource) ? projectFor(resource) : panelProjectRoot()
  if (!root) {
    vscode.window.showErrorMessage('Open a SysOneScript project folder first.')
    return
  }
  const name = await vscode.window.showInputBox({
    prompt: 'Connector name (installed under sos_modules/<name>/module.toml)',
    placeHolder: 'e.g. stripe, github, crm',
    ignoreFocusOut: true,
    validateInput: value => isValidConnectorName(value) ? undefined : 'Use lowercase letters, digits, - or _ starting with a letter.',
  })
  if (!name) return
  const sourceMode = await vscode.window.showQuickPick(
    [
      { label: 'Select local OpenAPI JSON/YAML file…', mode: 'file' },
      { label: 'Enter OpenAPI spec URL…', mode: 'url' },
    ],
    { placeHolder: 'How would you like to provide the OpenAPI 3.0/3.1 spec?' }
  )
  if (!sourceMode) return
  let specSource
  if (sourceMode.mode === 'file') {
    const picked = await vscode.window.showOpenDialog({
      canSelectMany: false,
      defaultUri: vscode.Uri.file(root),
      filters: { 'OpenAPI Spec': ['json', 'yaml', 'yml'] },
      openLabel: 'Import OpenAPI Spec',
    })
    if (!picked || !picked.length) return
    specSource = picked[0].fsPath
  } else {
    specSource = await vscode.window.showInputBox({
      prompt: 'OpenAPI 3.0/3.1 spec URL',
      placeHolder: 'https://api.example.com/openapi.json',
      ignoreFocusOut: true,
      validateInput: value => /^https?:\/\//i.test(value.trim()) ? undefined : 'Enter an http:// or https:// URL.',
    })
    if (!specSource) return
  }
  const baseUrl = await vscode.window.showInputBox({
    prompt: 'Optional base URL override (leave blank to use spec servers[0])',
    placeHolder: 'https://api.example.com',
    ignoreFocusOut: true,
  })
  if (baseUrl === undefined) return
  const secret = await vscode.window.showInputBox({
    prompt: 'Optional auth secret env var (leave blank to auto-detect from spec)',
    placeHolder: 'e.g. CRM_API_KEY',
    ignoreFocusOut: true,
  })
  if (secret === undefined) return
  try {
    const out = await captureRunner(
      buildConnectorAddArgs(name, specSource, { baseUrl, secret }),
      root
    )
    extensionState.output.appendLine('')
    extensionState.output.appendLine(out)
    extensionState.output.show(true)
    extensionState.tree?.refresh()
    const tomlPath = path.join(root, 'sos_modules', name.trim(), 'module.toml')
    const action = await vscode.window.showInformationMessage(
      `Imported OpenAPI connector "${name.trim()}".`,
      'Open module.toml'
    )
    if (action === 'Open module.toml' && fs.existsSync(tomlPath)) {
      const doc = await vscode.workspace.openTextDocument(vscode.Uri.file(tomlPath))
      await vscode.window.showTextDocument(doc, { preview: false })
    }
  } catch (error) {
    extensionState.output.appendLine(`Import OpenAPI connector failed: ${error.message}`)
    extensionState.output.show(true)
    vscode.window.showErrorMessage(`Import OpenAPI connector failed: ${error.message}`)
  }
}

async function restartServer() {
  try {
    await startServer()
    vscode.window.showInformationMessage('SysOneScript language server restarted.')
  } catch (error) {
    vscode.window.showErrorMessage(`SysOneScript language server could not start: ${error.message}`)
  }
}

class SysOneScriptDebugConfigurationProvider {
  async resolveDebugConfiguration(folder, config) {
	await extensionState.streamControlReady
    const root = folder?.uri.fsPath || workspaceRoot()
    const result = { ...config }
    result.type = 'sysonescript'
    result.request = 'launch'
    result.__sysoneEpoch = result.__sysoneEpoch ?? extensionState?.debugEpoch ?? 0
    result.name = result.name || 'Debug SysOneScript'
    result.cwd = result.cwd || root
	result.streamSession = result.streamSession || `debug-${Date.now()}-${crypto.randomBytes(4).toString('hex')}`
	result.__sysoneLaunchId = result.__sysoneLaunchId || `launch-${Date.now()}-${crypto.randomBytes(4).toString('hex')}`
	result.streamControl = extensionState.streamControlAddress
    if (!result.program) {
      const editorFile = fileFor(vscode.window.activeTextEditor?.document.uri)
      if (editorFile) result.program = editorFile
      else {
        const entries = root ? discoverEntrypoints(root) : []
        if (entries.length === 1) result.program = entries[0]
      }
    }
    if (!result.program) {
      vscode.window.showErrorMessage('Choose a SysOneScript program to debug.')
      return undefined
    }
	extensionState.streamStore.begin(result.streamSession, {label:`Debug ${path.basename(result.program)}`, root, file:result.program})
	const timer = setTimeout(() => endPendingDebugStream(extensionState, result.__sysoneLaunchId, 1), 30000)
	extensionState.pendingDebugStreams.set(result.__sysoneLaunchId, {session:result.streamSession, timer})
	extensionState.streamsTree.refresh()
    return result
  }
}

class SysOneScriptDebugAdapterFactory {
  createDebugAdapterDescriptor(session) {
    const folder = session.workspaceFolder?.uri.fsPath || workspaceRoot()
    return new vscode.DebugAdapterExecutable(runnerCommand(), ['debug'], {
      cwd: folder,
      env: {...serverEnvironment(), SOS_STREAM_TOKEN: extensionState.streamsServer.token},
    })
  }
}

function activate(context) {
  const output = vscode.window.createOutputChannel('SysOneScript')
  const runOutput = vscode.window.createOutputChannel('SysOneScript Run')
  const streamsOutput = vscode.window.createOutputChannel('SysOneScript Streams')
  const diagnostics = vscode.languages.createDiagnosticCollection('sysonescript')
  const tree = new SysOneScriptTreeProvider()
  const streamsTree = new StreamsTreeProvider()
  const streamStore = new StreamStore()
  const streamsServer = new StreamControlServer({
    onEvent(session, event) {
      streamStore.apply(session, event)
      streamsOutput.appendLine(traceLine(session, event))
      streamsTree.refresh()
    },
    onDisconnect() { streamsTree.refresh() },
    onBye(session, dropped) {
      output.appendLine(`Stream inspector: session ${session} ended; ${dropped} lifecycle events dropped (snapshots remain authoritative)`)
      streamsTree.refresh()
    },
	onError(error) { output.appendLine(`Stream inspector: ${error.message}`) },
  })
  const state = {
    output,
    runOutput,
    streamsOutput,
    diagnostics,
    tree,
    streamsTree,
    streamStore,
    streamsServer,
    streamControlAddress: undefined,
    streamControlReady: undefined,
    streamRefreshActive: false,
    streamRefreshTimer: undefined,
    client: null,
    ready: null,
    opened: new Set(),
		processes: new Set(),
		stoppedProcesses: new WeakSet(),
		actionProcesses: new Map(),
		debugSessions: new Set(),
		debugLaunches: new Set(),
		pendingDebugStreams: new Map(),
    panelRuns: new Map(),
    treeView: null,
    extensionPath: context.extensionPath,
    extensionVersion: context.extension.packageJSON.version,
    cliVersions: undefined,
    versionWarningShown: false,
    secrets: context.secrets,
    jevToken: undefined,
    tokenReady: undefined,
    semanticAnalyses: new Map(),
    semanticLensEmitter: undefined,
    serverGeneration: 0,
    serverStart: Promise.resolve(),
    serverStartsPending: 0,
    disposed: false,
    debugEpoch: 0,
    stoppedDebugSessions: new Set(),
  }
  extensionState = state
  state.tokenReady = context.secrets.get(JEV_SECRET_KEY).then(token => {
    if (!state.disposed) state.jevToken = token || undefined
  })
  context.subscriptions.push(output, runOutput, streamsOutput, diagnostics)

  state.streamControlReady = streamsServer.start().then(address => { if (!state.disposed) state.streamControlAddress = address }).catch(error => output.appendLine(`Stream inspector unavailable: ${error.message}`))
  state.streamRefreshTimer = setInterval(() => refreshStreams().catch(() => {}), 250)

  extensionState.treeView = vscode.window.createTreeView('sysonescript.project', { treeDataProvider: tree, showCollapseAll: false })
  context.subscriptions.push(extensionState.treeView)
  state.streamsTreeView = vscode.window.createTreeView('sysonescript.streams', {treeDataProvider:streamsTree, showCollapseAll:false})
  context.subscriptions.push(state.streamsTreeView)
  context.subscriptions.push(vscode.debug.registerDebugConfigurationProvider('sysonescript', new SysOneScriptDebugConfigurationProvider()))
	context.subscriptions.push(vscode.debug.registerDebugAdapterDescriptorFactory('sysonescript', new SysOneScriptDebugAdapterFactory()))
	context.subscriptions.push(vscode.debug.onDidStartDebugSession(session => {
		if (session.type !== 'sysonescript') return
		const state = extensionState
		if (!state) return
		state.debugSessions.add(session)
		updateRunningUI()
		endPendingDebugStream(state, session.configuration.__sysoneLaunchId, 0, false)
		if (state.disposed || (session.configuration.__sysoneEpoch ?? -1) < state.debugEpoch) {
			state.stoppedDebugSessions.add(session.id)
			vscode.debug.stopDebugging(session)
		}
	}))
	context.subscriptions.push(vscode.debug.onDidTerminateDebugSession(session => {
		if (session.type === 'sysonescript') {
      const state = extensionState
			state?.debugSessions.delete(session)
      updateRunningUI()
      output.appendLine('SysOneScript debugger session ended.')
      const stopped = state?.stoppedDebugSessions.delete(session.id)
		const streamSession = session.configuration.streamSession
		if (streamSession) { state?.streamStore.end(streamSession, stopped ? 1 : 0); state?.streamsTree.refresh() }
      setPanelRun('debug', { status: stopped ? 'stopped' : 'success', label: stopped ? 'Debug session stopped' : 'Debug session ended' })
    }
  }))

  registerDocumentSync(context)
  registerLanguageProviders(context)
  context.subscriptions.push(vscode.commands.registerCommand('sysonescript.analyze', analyzeActiveDocument))
  context.subscriptions.push(vscode.commands.registerCommand('sysonescript.plan', planActiveDocument))
  context.subscriptions.push(vscode.commands.registerCommand('sysonescript.splitBook', splitBookActiveDocument))
  context.subscriptions.push(vscode.commands.registerCommand('sysonescript.intentGraph', inspectIntentGraphActiveDocument))
  context.subscriptions.push(vscode.commands.registerCommand('sysonescript.dryRun', dryRunFile))
  context.subscriptions.push(vscode.commands.registerCommand('sysonescript.preflight', preflightFile))
  context.subscriptions.push(vscode.commands.registerCommand('sysonescript.runReadOnly', runReadOnlyFile))
  context.subscriptions.push(vscode.commands.registerCommand('sysonescript.runAutoSnapshot', runAutoSnapshotFile))
  context.subscriptions.push(vscode.commands.registerCommand('sysonescript.refine', refineActiveDocument))
  context.subscriptions.push(vscode.commands.registerCommand('sysonescript.importConnector', importOpenAPIConnector))
  context.subscriptions.push(vscode.commands.registerCommand('sysonescript.traceFile', traceActiveDocument))
  context.subscriptions.push(vscode.commands.registerCommand('sysonescript.rollbackSnapshot', rollbackLatestSnapshot))
  context.subscriptions.push(vscode.commands.registerCommand('sysonescript.scaffoldRecipe', scaffoldRecipeModule))
  context.subscriptions.push(vscode.commands.registerCommand('sysonescript.daemonStatus', showDaemonStatus))
  context.subscriptions.push(vscode.commands.registerCommand('sysonescript.listCatalogTables', listCatalogTables))
  context.subscriptions.push(vscode.commands.registerCommand('sysonescript.inspectCatalogTable', inspectCatalogTable))
  context.subscriptions.push(vscode.commands.registerCommand('sysonescript.restartServer', restartServer))
  context.subscriptions.push(vscode.commands.registerCommand('sysonescript.selectEntrypoint', selectEntrypoint))
  context.subscriptions.push(vscode.commands.registerCommand('sysonescript.runProject', runProject))
  context.subscriptions.push(vscode.commands.registerCommand('sysonescript.runFile', runFile))
  context.subscriptions.push(vscode.commands.registerCommand('sysonescript.checkProject', checkProject))
  context.subscriptions.push(vscode.commands.registerCommand('sysonescript.buildProject', buildProject))
  context.subscriptions.push(vscode.commands.registerCommand('sysonescript.explainFile', explainFile))
  context.subscriptions.push(vscode.commands.registerCommand('sysonescript.canonicalizeFile', canonicalizeActiveDocument))
  context.subscriptions.push(vscode.commands.registerCommand('sysonescript.canonicalizeLine', canonicalizeAnalyzedLine))
  context.subscriptions.push(vscode.commands.registerCommand('sysonescript.debugFile', debugFile))
  context.subscriptions.push(vscode.commands.registerCommand('sysonescript.debugProject', debugProject))
  context.subscriptions.push(vscode.commands.registerCommand('sysonescript.stop', stopProcesses))
  context.subscriptions.push(vscode.commands.registerCommand('sysonescript.showRunOutput', showRunOutput))
  context.subscriptions.push(vscode.commands.registerCommand('sysonescript.stopStream', stopStream))
  context.subscriptions.push(vscode.commands.registerCommand('sysonescript.refreshStreams', () => refreshStreams()))
  context.subscriptions.push(vscode.commands.registerCommand('sysonescript.showStreamsOutput', showStreamsOutput))
  context.subscriptions.push(vscode.commands.registerCommand('sysonescript.clearFinishedStreams', clearFinishedStreams))
  context.subscriptions.push(vscode.commands.registerCommand('sysonescript.setJevToken', setJevToken))
  context.subscriptions.push(vscode.commands.registerCommand('sysonescript.clearJevToken', clearJevToken))
  context.subscriptions.push(vscode.commands.registerCommand('sysonescript.showJevStatus', showJevStatus))
  context.subscriptions.push(vscode.commands.registerCommand('sysonescript.selectIconTheme', selectIconTheme))
  context.subscriptions.push(vscode.commands.registerCommand('sysonescript.openWelcome', openWelcome))
  context.subscriptions.push(vscode.commands.registerCommand('sysonescript.getCli', getCli))
  context.subscriptions.push(vscode.commands.registerCommand('sysonescript.updateCli', updateCli))
  context.subscriptions.push(vscode.commands.registerCommand('sysonescript.checkCliVersions', () => refreshCliVersions(true)))
  context.subscriptions.push(vscode.commands.registerCommand('sysonescript.refresh', () => tree.refresh()))
  context.subscriptions.push(vscode.commands.registerCommand('sysonescript.runHelper', runHelper))
  context.subscriptions.push(vscode.commands.registerCommand('sysonescript.moduleOpen', moduleOpen))
  context.subscriptions.push(vscode.commands.registerCommand('sysonescript.moduleCheck', moduleCheck))
  context.subscriptions.push(vscode.commands.registerCommand('sysonescript.moduleDoctor', moduleDoctor))
  context.subscriptions.push(vscode.commands.registerCommand('sos.analyze', analyzeActiveDocument))
  context.subscriptions.push(vscode.workspace.onDidChangeWorkspaceFolders(() => tree.refresh()))
  context.subscriptions.push(vscode.workspace.onDidCreateFiles(() => tree.refresh()))
  context.subscriptions.push(vscode.workspace.onDidDeleteFiles(() => tree.refresh()))
	context.subscriptions.push(vscode.workspace.onDidRenameFiles(() => tree.refresh()))
	const helperWatcher = vscode.workspace.createFileSystemWatcher('**/.vscode/sysonescript.json')
	context.subscriptions.push(helperWatcher)
	context.subscriptions.push(helperWatcher.onDidChange(() => tree.refresh()), helperWatcher.onDidCreate(() => tree.refresh()), helperWatcher.onDidDelete(() => tree.refresh()))
	const moduleWatcher = vscode.workspace.createFileSystemWatcher('**/sos.toml')
	context.subscriptions.push(moduleWatcher)
	context.subscriptions.push(moduleWatcher.onDidChange(() => tree.refresh()), moduleWatcher.onDidCreate(() => tree.refresh()), moduleWatcher.onDidDelete(() => tree.refresh()))
	context.subscriptions.push(vscode.workspace.onDidGrantWorkspaceTrust(() => tree.refresh()))
  context.subscriptions.push(vscode.window.onDidChangeActiveTextEditor(() => tree.refresh()))
  context.subscriptions.push(vscode.workspace.onDidChangeConfiguration(event => {
    if (event.affectsConfiguration('sysonescript.server') || event.affectsConfiguration('sysonescript.trace.server')) {
      restartServer().catch(() => {})
    }
  }))

  extensionState.tokenReady.then(() => startServer()).catch(() => {})
  refreshCliVersions(true).catch(() => {})
}

async function deactivate() {
	const state = extensionState
	if (!state) return
	state.disposed = true
	state.serverGeneration++
	state.debugEpoch++
	clearInterval(state.streamRefreshTimer)
	for (const pending of state.pendingDebugStreams.values()) clearTimeout(pending.timer)
	state.pendingDebugStreams.clear()
	await state.streamsServer?.close().catch(() => {})
	if (state.client) await state.client.stop()
	for (const child of state?.processes || []) child.kill()
	await Promise.allSettled([...state.debugLaunches])
	for (const session of state?.debugSessions || []) await vscode.debug.stopDebugging(session)
	extensionState = undefined
}

module.exports = { activate, deactivate }
