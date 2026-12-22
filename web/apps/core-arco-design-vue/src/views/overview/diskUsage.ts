import type { SystemOverview } from '@/api/modules/system'

type DiskUsage = SystemOverview['disks'][number]

// 同一文件系统的多个挂载点只计一次；Docker overlay 层共享宿主容量，不单独累加。
export function getDiskOverview(disks: readonly DiskUsage[]) {
  const byFilesystem = new Map<string, DiskUsage>()
  for (const disk of disks) {
    if (disk.total <= 0 || (disk.fsType === 'overlay' && disk.mountpoint !== '/')) {
      continue
    }
    const key = disk.device ? `${disk.fsType}:${disk.device}` : disk.mountpoint
    // 根文件系统也可能有绑定挂载，优先用 / 作为显示名称。
    if (!byFilesystem.has(key) || disk.mountpoint === '/') {
      byFilesystem.set(key, disk)
    }
  }

  let total = 0
  let used = 0
  const filesystems = Array.from(byFilesystem.values(), (disk) => {
    total += disk.total
    used += disk.used
    return { ...disk, usagePercent: disk.used / disk.total * 100 }
  })
  return {
    filesystems,
    summary: total > 0 ? { total, used, usagePercent: used / total * 100 } : undefined,
  }
}
