import assert from 'node:assert/strict'
import test from 'node:test'

import { snapshotRestoreTarget } from '../src/snapshot-restore-target.js'

test('prefills a single directory source as the restore target', () => {
  assert.equal(
    snapshotRestoreTarget({ paths: ['/vol1/1000/456'] }),
    '/vol1/1000/456',
  )
})

test('prefills a single file source as the restore target', () => {
  assert.equal(
    snapshotRestoreTarget({ paths: ['/vol1/1000/Documents/report.pdf'] }),
    '/vol1/1000/Documents/report.pdf',
  )
})

test('uses the common parent for multiple sources', () => {
  assert.equal(
    snapshotRestoreTarget({
      paths: ['/vol1/1000/a', '/vol1/1000/b'],
    }),
    '/vol1/1000',
  )
  assert.equal(
    snapshotRestoreTarget({
      paths: ['/vol1/1000/a', '/vol1/1000/b/c'],
    }),
    '/vol1/1000',
  )
})

test('does not use the filesystem root as a restore target', () => {
  assert.equal(snapshotRestoreTarget({ paths: ['/vol1'] }), '/vol1')
  assert.equal(snapshotRestoreTarget({ paths: ['/'] }), '')
})

test('falls back to the selected path parent when snapshot metadata is absent', () => {
  assert.equal(
    snapshotRestoreTarget({}, '/vol1/1000/Documents/file.txt'),
    '/vol1/1000/Documents',
  )
  assert.equal(snapshotRestoreTarget({}, '/file.txt'), '')
})
