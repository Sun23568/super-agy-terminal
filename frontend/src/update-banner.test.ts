import { describe, expect, it } from 'vitest'
import {
  computePipeline,
  formatBuildTime,
  formatProgressPercent,
  formatProgressText,
  formatVersionLabel,
} from './update-banner'

const sampleStatus = {
  currentVersion: '0.1.0',
  latestVersion: '0.2.0',
  available: true,
  skipped: false,
  staged: false,
  notes: 'notes',
  releaseUrl: 'https://github.com/Sun23568/super-agy-terminal/releases',
}

describe('update-banner helpers', () => {
  it('formats version labels cleanly', () => {
    expect(formatVersionLabel('dev')).toBe('dev')
    expect(formatVersionLabel('')).toBe('dev')
    expect(formatVersionLabel('0.2.0')).toBe('v0.2.0')
    expect(formatVersionLabel('v1.0.1')).toBe('v1.0.1')
  })

  it('formats download progress text and percentage', () => {
    const mb = 1024 * 1024
    expect(formatProgressText(5 * mb, 10 * mb)).toBe('50%（5.0 MB / 10.0 MB）')
    expect(formatProgressText(12 * mb, 10 * mb)).toBe('100%（12.0 MB / 10.0 MB）')
    expect(formatProgressText(2.5 * mb, 0)).toBe('2.5 MB')
    expect(formatProgressPercent(3, 10)).toBe(30)
    expect(formatProgressPercent(5, 0)).toBe(0)
  })

  it('formats build timestamps cleanly and preserves unparseable values', () => {
    expect(formatBuildTime('')).toBe('')
    expect(formatBuildTime('not-a-date')).toBe('not-a-date')
    expect(formatBuildTime('2026-12-22T02:29:27Z')).toMatch(/^\d{4}-\d{2}-\d{2} \d{2}:\d{2}$/)
  })

  it('maps update flow states to the 3-stage pipeline rail', () => {
    expect(computePipeline({ kind: 'idle' })).toEqual({
      steps: ['pending', 'pending', 'pending'],
      fillPercent: 0,
    })
    expect(computePipeline({ kind: 'checking' }).steps).toEqual(['active', 'pending', 'pending'])
    expect(computePipeline({ kind: 'available', status: sampleStatus })).toEqual({
      steps: ['done', 'pending', 'pending'],
      fillPercent: 50,
    })
    expect(computePipeline({ kind: 'downloading', status: sampleStatus, downloaded: 5, total: 10 })).toEqual({
      steps: ['done', 'active', 'pending'],
      fillPercent: 75,
    })
    expect(computePipeline({ kind: 'ready', status: { ...sampleStatus, staged: true } })).toEqual({
      steps: ['done', 'done', 'active'],
      fillPercent: 100,
    })
    expect(computePipeline({ kind: 'error', message: 'fail', releaseUrl: '' }).steps).toEqual([
      'error',
      'pending',
      'pending',
    ])
  })
})
