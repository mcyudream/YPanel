import assert from 'node:assert/strict'
// eslint-disable-next-line test/no-import-node-test
import test from 'node:test'
import { getDiskOverview } from '../apps/core-arco-design-vue/src/views/overview/diskUsage.ts'

function disk(mountpoint, device, total, used, fsType = 'ext4') {
  return { mountpoint, device, total, used, free: total - used, fsType, usagePercent: 0 }
}

test('lists each filesystem once and weights the summary by capacity', () => {
  const entries = [
    disk('/mnt/root-bind', '/dev/sda1', 200, 120),
    disk('/data', '/dev/sdb1', 800, 60),
    disk('/', '/dev/sda1', 200, 120),
    disk('/mnt/docker/merged', 'overlay', 200, 120, 'overlay'),
    disk('/mnt/empty', '/dev/sdc1', 0, 0),
  ]
  const { filesystems, summary } = getDiskOverview(entries)
  assert.deepEqual(filesystems.map(d => [d.mountpoint, d.usagePercent]), [['/', 60], ['/data', 7.5]])
  assert.deepEqual(summary, { total: 1000, used: 180, usagePercent: 18 })
  assert.equal(entries[2].usagePercent, 0)
})

test('keeps equal-size disks distinct and uses mountpoints for older agents', () => {
  const entries = [
    disk('/', '/dev/sda1', 100, 25),
    disk('/data', '/dev/sdb1', 100, 25),
    disk('/archives', undefined, 100, 25),
    disk('/backups', undefined, 100, 25),
    disk('/backups', undefined, 100, 25),
  ]
  const { filesystems, summary } = getDiskOverview(entries)
  assert.deepEqual(filesystems.map(d => d.mountpoint), ['/', '/data', '/archives', '/backups'])
  assert.deepEqual(summary, { total: 400, used: 100, usagePercent: 25 })
})

test('keeps container root usage, but does not count other overlay mounts', () => {
  const volume = disk('/', 'overlay', 100, 25, 'overlay')
  const merged = disk('/mnt/docker/merged', 'overlay', 100, 25, 'overlay')
  assert.deepEqual(getDiskOverview([volume, merged]).filesystems, [{ ...volume, usagePercent: 25 }])
  assert.deepEqual(getDiskOverview([merged]), { filesystems: [], summary: undefined })
  assert.deepEqual(getDiskOverview([]), { filesystems: [], summary: undefined })
})
