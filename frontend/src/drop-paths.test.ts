import { describe, expect, test } from 'vitest'
import { formatDropped } from './drop-paths'

describe('formatDropped', () => {
  test('converts Windows drive path in agy mode', () => {
    expect(formatDropped(['D:\\project\\a.go'], 'agy')).toBe('/mnt/d/project/a.go ')
  })

  test('single-quotes paths with spaces, unicode, or parentheses in agy mode', () => {
    expect(formatDropped(['D:\\我的 项目\\a (1).md'], 'agy')).toBe(
      "'/mnt/d/我的 项目/a (1).md' ",
    )
  })

  test('escapes single quotes in agy mode', () => {
    expect(formatDropped(["C:\\it's\\x"], 'agy')).toBe("'/mnt/c/it'\\''s/x' ")
  })

  test('converts wsl.localhost AgentDeck UNC path in agy mode', () => {
    expect(formatDropped(['\\\\wsl.localhost\\AgentDeck\\home\\a.txt'], 'agy')).toBe(
      '/home/a.txt ',
    )
  })

  test('converts wsl$ agentdeck UNC path case-insensitively in agy mode', () => {
    expect(formatDropped(['\\\\wsl$\\agentdeck\\home\\a'], 'agy')).toBe('/home/a ')
  })

  test('keeps other UNC paths verbatim in agy mode', () => {
    expect(formatDropped(['\\\\server\\share\\a'], 'agy')).toBe('\\\\server\\share\\a ')
  })

  test('keeps non-AgentDeck WSL distro UNC paths verbatim in agy mode', () => {
    expect(formatDropped(['\\\\wsl.localhost\\Ubuntu\\home\\a'], 'agy')).toBe(
      '\\\\wsl.localhost\\Ubuntu\\home\\a ',
    )
  })

  test('converts drive root in agy mode', () => {
    expect(formatDropped(['D:\\'], 'agy')).toBe('/mnt/d ')
  })

  test('leaves safe POSIX symbols unquoted in agy mode', () => {
    expect(formatDropped(['D:\\a._-~+@:b\\c'], 'agy')).toBe('/mnt/d/a._-~+@:b/c ')
  })

  test('double-quotes paths with spaces in plain mode', () => {
    expect(formatDropped(['D:\\a b\\c'], 'plain')).toBe('"D:\\a b\\c" ')
  })

  test.each(['&', '^', '%', '(', ')', '!', ';', ',', '='])(
    'double-quotes paths containing %s in plain mode',
    (ch) => {
      const p = `D:\\a${ch}b`
      expect(formatDropped([p], 'plain')).toBe(`"${p}" `)
    },
  )

  test('leaves plain paths without spaces or special chars unquoted', () => {
    expect(formatDropped(['D:\\project\\a.go'], 'plain')).toBe('D:\\project\\a.go ')
  })

  test('joins multiple paths with spaces and trailing space', () => {
    expect(formatDropped(['D:\\a', 'D:\\b'], 'agy')).toBe('/mnt/d/a /mnt/d/b ')
  })

  test('returns empty string for empty array', () => {
    expect(formatDropped([], 'agy')).toBe('')
    expect(formatDropped([], 'plain')).toBe('')
    expect(formatDropped([], 'agy', 'powershell')).toBe('')
  })

  test('keeps native Windows paths without /mnt conversion in PowerShell mode', () => {
    expect(formatDropped(['D:\\project\\a.go'], 'agy', 'powershell')).toBe('D:\\project\\a.go ')
    expect(formatDropped(['D:\\我的 项目\\a (1).md'], 'agy', 'powershell')).toBe('"D:\\我的 项目\\a (1).md" ')
    expect(formatDropped(['D:\\我的 项目\\a (1).md'], 'plain', 'powershell')).toBe("'D:\\我的 项目\\a (1).md' ")
    expect(formatDropped(["C:\\it's\\$var\\a.txt"], 'plain', 'powershell')).toBe("'C:\\it''s\\$var\\a.txt' ")
    expect(formatDropped(['\\\\wsl.localhost\\AgentDeck\\home\\a.txt'], 'agy', 'powershell')).toBe(
      '\\\\wsl.localhost\\AgentDeck\\home\\a.txt ',
    )
  })
})
