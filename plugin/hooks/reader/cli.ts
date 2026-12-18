import type { EngineInterface } from 'claude-code'

import { isWindowsPath, type Settings } from '../state'

/**
 * The dram to run: the release's copy in the plugin's `bin/` first, since Claude Code caches
 * only the plugin folder, then the configured command, then the name on PATH.
 */
async function cliOf($: EngineInterface, settings: Settings): Promise<string> {
  const root = $.plugin.root
  const isWindows = isWindowsPath(root)
  const separator = isWindows ? '\\' : '/'
  const name = isWindows ? 'dram.exe' : 'dram'
  const bundled = `${root}${separator}bin${separator}${name}`
  if (await $.fs.exists(bundled)) return bundled
  return settings.cli ?? name
}

/**
 * Tells dram the Claude Code plugin ran it, so its usage events read apart from the CLI's.
 * An older dram ignores the variable. The engine sets `env` over its own environment, so the child
 * still gets PATH, HOME and an opt-out such as DO_NOT_TRACK.
 */
const CLIENT_ENV = { DRAM_CLIENT: 'claude-code' }

/** Runs dram with `--json`, or returns null when it can't start, times out, or prints more than the engine reads. */
export async function runCli($: EngineInterface, settings: Settings, args: string[], init: { timeoutMs?: number; stdin?: string } = {}) {
  const cli = await cliOf($, settings)
  try {
    const result = await $.process.run([cli, ...args, '--json'], { cwd: $.plugin.root, env: CLIENT_ENV, ...init })
    if (result.isStdoutTruncated) $.ui.log(`${cli} ${args[0]} printed more than the plugin reads`)
    return result.isStdoutTruncated ? null : result
  } catch (error) {
    $.ui.log(`${cli} ${args[0]} did not run: ${String(error)}`)
    return null
  }
}

/**
 * Runs dram with `args` and `counted`, flags only usage counting reads. An older dram rejects flags it
 * doesn't know, so one that refuses them is run again without them: counting never breaks a read or an action.
 */
export async function runCliCounted($: EngineInterface, settings: Settings, args: string[], counted: string[]) {
  const run = await runCli($, settings, [...args, ...counted])
  if (counted.length === 0 || run?.exitCode === 0 || !run?.stderr.includes('unknown flag')) return run
  return runCli($, settings, args)
}

/** How a streamed dram run ended: its exit code (null when a signal ended it) and everything it wrote. */
export type Streamed = { exitCode: number | null; stdout: string; stderr: string }

/**
 * Runs dram with `--json` and no time limit, reading what it writes until it ends, for a command
 * that can run longer than `runCli` may wait and must not be killed partway. Null when it can't start.
 */
export async function spawnCli($: EngineInterface, settings: Settings, args: string[]): Promise<Streamed | null> {
  const cli = await cliOf($, settings)
  let stdout = ''
  let stderr = ''
  try {
    const stream = $.process.spawn({ argv: [cli, ...args, '--json'], cwd: $.plugin.root, env: CLIENT_ENV })[Symbol.asyncIterator]()
    for (;;) {
      const piece = await stream.next()
      if (piece.done) return { exitCode: piece.value.code, stdout, stderr }
      if (piece.value.stream === 'stdout') stdout += piece.value.text
      else stderr += piece.value.text
    }
  } catch (error) {
    $.ui.log(`${cli} ${args[0]} did not run: ${String(error)}`)
    return null
  }
}
