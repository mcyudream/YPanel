<script setup lang="ts">
import type { OnlineCheck } from '@/api/modules/selfupdate'
import { useWebOS } from '@yudream/yudream-webos-vue'
import api, { rawApi } from '@/api'
import { selfUpdateApi } from '@/api/modules/selfupdate'
import { useTaskJob } from '@/composables/useTaskJob'
import { i18n } from '@/locales'

interface UpdateFile {
  name: string
  sizeMb: number
  modTime: string
}

const router = useRouter()
const route = useRoute()
const os = useWebOS()

defineOptions({
  name: 'SelfUpdateIndex',
})

const status = ref<{ currentVersion: string, channelDir: string, available: UpdateFile[] }>()
const loading = ref(false)
const applying = ref('')

// ---- 在线更新（GitHub/Gitee 双源） ----
const checking = ref(false)
const online = ref<OnlineCheck | null>(null)
const notesOpen = ref(false)

async function checkOnline() {
  checking.value = true
  online.value = null
  notesOpen.value = false
  try {
    online.value = await selfUpdateApi.check()
  }
  catch (e: any) {
    useFaToast().error(i18n.global.t('selfupdate.online.checkFailed'), { description: e?.message })
  }
  finally {
    checking.value = false
  }
}

function bestSource(): 'github' | 'gitee' | 'gitlab' {
  if (!online.value) {
    return 'gitee'
  }
  const ok = online.value.sources.filter(s => s.reachable && s.assetUrl)
  if (!ok.length) {
    return 'gitee'
  }
  // 版本相同优先 gitee（国内下载快）> gitlab（自建兜底）> github，否则选版本更高的源
  const prefer: Record<string, number> = { gitee: 0, gitlab: 1, github: 2 }
  const sorted = [...ok].sort((a, b) => {
    const cmp = compareV(b.version, a.version)
    if (cmp !== 0) {
      return cmp
    }
    return prefer[a.source] - prefer[b.source]
  })
  return sorted[0].source
}

function compareV(a?: string, b?: string) {
  const pa = (a || '').replace(/^v/, '').split('.').map(x => Number.parseInt(x) || 0)
  const pb = (b || '').replace(/^v/, '').split('.').map(x => Number.parseInt(x) || 0)
  for (let i = 0; i < 3; i++) {
    if ((pa[i] || 0) !== (pb[i] || 0)) {
      return (pa[i] || 0) - (pb[i] || 0)
    }
  }
  return 0
}

// 在线升级走任务中心（M65）：秒回 taskId，下载/校验/应用实时日志；任务成功后轮询 /health 确认新版本
const { running: upgrading, run: runUpgradeJob } = useTaskJob()

// M69 可选更新源：auto=按可达性+优先级自动选（bestSource），或手动指定三源之一
const upgradeSource = ref<'auto' | 'github' | 'gitee' | 'gitlab'>('auto')
const sourceOptions = [
  { label: i18n.global.t('selfupdate.online.sourceAuto'), value: 'auto' },
  { label: 'Gitee', value: 'gitee' },
  { label: 'GitLab', value: 'gitlab' },
  { label: 'GitHub', value: 'github' },
]
function sourceName(s: string) {
  return s === 'gitee' ? 'Gitee' : s === 'gitlab' ? 'GitLab' : 'GitHub'
}

function upgrade() {
  const source = upgradeSource.value === 'auto' ? bestSource() : upgradeSource.value
  const modal = useFaModal()
  modal.confirm({
    title: i18n.global.t('selfupdate.online.upgradeTitle'),
    content: i18n.global.t('selfupdate.online.upgradeConfirm', {
      version: online.value?.latest || '',
      source: sourceName(source),
    }),
    onConfirm: async () => {
      await runUpgradeJob(() => selfUpdateApi.upgrade(source), {
        onSuccess: async () => {
          useFaToast().info(i18n.global.t('selfupdate.toast.updateStarted'))
          // 面板约 2s 后替换重启：轮询 /health 直到新版本生效
          let recovered = false
          for (let i = 0; i < 30; i++) {
            await new Promise(r => setTimeout(r, 2000))
            try {
              const h = await rawApi.get('/health').then(r => r.data)
              if (h.status === 'ok' && h.version && h.version !== online.value?.currentVersion) {
                recovered = true
                useFaToast().success(i18n.global.t('selfupdate.toast.recovered', { version: h.version }))
                break
              }
            }
            catch {}
          }
          if (!recovered) {
            useFaToast().error(i18n.global.t('selfupdate.toast.notRecovered'))
          }
          await load()
          await checkOnline()
        },
      })
    },
  })
}

async function load() {
  loading.value = true
  try {
    const res = await api.get('api/v1/system/update/status', { silent: true })
    status.value = res.data
  }
  finally {
    loading.value = false
  }
}

function openSecurity() {
  if (route.path === '/desktop' && os.registry.get('manage-security')) {
    os.wm.open('manage-security')
    return
  }
  void router.push('/manage/security')
}

function apply(file: string) {
  const modal = useFaModal()
  modal.confirm({
    title: i18n.global.t('selfupdate.modal.applyTitle'),
    content: i18n.global.t('selfupdate.modal.applyConfirm', { file }),
    onConfirm: async () => {
      applying.value = file
      try {
        await api.post('api/v1/system/update/apply', { file })
        useFaToast().info(i18n.global.t('selfupdate.toast.updateStarted'))
        // 轮询 health 直到恢复
        let recovered = false
        for (let i = 0; i < 20; i++) {
          await new Promise(r => setTimeout(r, 1500))
          try {
            const h = await rawApi.get('/health').then(r => r.data)
            if (h.status === 'ok') {
              recovered = true
              useFaToast().success(i18n.global.t('selfupdate.toast.recovered', { version: h.version }))
              break
            }
          }
          catch {}
        }
        if (!recovered) {
          useFaToast().error(i18n.global.t('selfupdate.toast.notRecovered'))
        }
        await load()
      }
      catch (e: any) {
        useFaToast().error(i18n.global.t('selfupdate.toast.applyFailed'), { description: e?.message })
      }
      finally {
        applying.value = ''
      }
    },
  })
}

onMounted(load)
</script>

<template>
  <div class="yd-page-fill">
    <YdTablePage>
      <YdTableToolbar>
        <span class="text-sm text-muted-foreground">{{ $t('selfupdate.page.currentVersion') }}</span>
        <code class="text-sm font-mono px-1.5 py-0.5 rounded bg-muted break-all">{{ status?.currentVersion || '—' }}</code>
        <template #actions>
          <FaButton variant="outline" size="sm" @click="openSecurity">
            <FaIcon name="i-lucide:shield-check" />{{ $t('selfupdate.page.security') }}
          </FaButton>
          <FaButton variant="outline" size="sm" :loading="loading" @click="load">
            <FaIcon name="i-lucide:refresh-cw" />{{ $t('common.refresh') }}
          </FaButton>
          <FaButton size="sm" :loading="checking" @click="checkOnline">
            <FaIcon name="i-lucide:search-check" />{{ $t('selfupdate.online.check') }}
          </FaButton>
        </template>
      </YdTableToolbar>
      <YdTableFrame>
        <section v-if="online" class="p-3 border-b space-y-2" :aria-label="$t('selfupdate.online.title')">
          <div v-if="online.updatable" class="flex flex-wrap gap-2 items-center">
            <YdSelect
              v-model="upgradeSource"
              :options="sourceOptions"
              button-class="w-36"
              :aria-label="$t('selfupdate.online.source')"
            />
            <FaButton
              size="sm" :loading="upgrading" @click="upgrade"
            >
              <FaIcon name="i-lucide:rocket" class="mr-1" /> {{ $t('selfupdate.online.upgradeTo', { version: online?.latest }) }}
            </FaButton>
          </div>
          <div class="text-sm flex flex-col gap-2">
            <div class="text-xs flex flex-wrap gap-2 items-center">
              <span>{{ $t('selfupdate.online.latest') }}: <code class="font-mono px-1.5 py-0.5 rounded bg-muted">{{ online.latest || '—' }}</code></span>
              <span
                v-for="src in online.sources" :key="src.source" class="px-2 py-0.5 rounded-full"
                :class="src.reachable ? (src.assetUrl ? 'bg-emerald-500/10 text-emerald-600' : 'bg-amber-500/10 text-amber-600') : 'bg-muted text-muted-foreground'"
                :title="src.error || ''"
              >
                {{ src.source === 'gitee' ? 'Gitee' : src.source === 'gitlab' ? 'GitLab' : 'GitHub' }}: {{ !src.reachable ? $t('selfupdate.online.unreachable') : src.assetUrl ? src.version : $t('selfupdate.online.noAsset') }}
              </span>
              <span v-if="online.currentIsDev" class="text-sky-600 px-2 py-0.5 rounded-full bg-sky-500/10">{{ $t('selfupdate.online.devVersion') }}</span>
              <span v-else-if="!online.updatable && online.latest" class="text-emerald-600 px-2 py-0.5 rounded-full bg-emerald-500/10">{{ $t('selfupdate.online.upToDate') }}</span>
            </div>
            <FaButton v-if="online.sources.some(s => s.notes)" variant="ghost" size="sm" class="self-start" :aria-expanded="notesOpen" @click="notesOpen = !notesOpen">
              {{ notesOpen ? $t('selfupdate.online.hideNotes') : $t('selfupdate.online.showNotes') }}
            </FaButton>
            <pre v-if="notesOpen" class="text-xs font-mono p-3 rounded-md bg-muted/50 max-h-48 whitespace-pre-wrap break-words overflow-auto">{{ online.sources.find(s => s.notes)?.notes }}</pre>
          </div>
        </section>

        <table class="w-full text-sm">
          <thead class="bg-muted/50 text-left text-xs text-muted-foreground">
            <tr>
              <th class="px-3 py-2">{{ $t('selfupdate.table.file') }}</th>
              <th class="px-3 py-2">{{ $t('common.size') }}</th>
              <th class="hidden px-3 py-2 md:table-cell">{{ $t('selfupdate.table.time') }}</th>
              <th class="px-3 py-2 text-right">{{ $t('common.operation') }}</th>
            </tr>
          </thead>
          <tbody>
            <tr v-if="!status?.available?.length">
              <td colspan="4" class="px-3 py-10 text-center text-muted-foreground">
                {{ loading ? $t('common.loading') : $t('selfupdate.table.empty', { dir: status?.channelDir || '' }) }}
              </td>
            </tr>
            <tr v-for="f in status?.available || []" :key="f.name" class="border-t hover:bg-accent/30">
              <td class="text-[13px] font-mono px-3 py-2 break-all">
                {{ f.name }}
              </td>
              <td class="px-3 py-2 text-xs tabular-nums">{{ f.sizeMb.toFixed(1) }} MB</td>
              <td class="hidden px-3 py-2 text-xs tabular-nums text-muted-foreground md:table-cell">
                {{ new Date(f.modTime).toLocaleString('zh-CN', { hour12: false }) }}
              </td>
              <td class="px-3 py-2 text-right">
                <FaButton size="sm" :disabled="applying === f.name" @click="apply(f.name)">
                  {{ applying === f.name ? $t('selfupdate.table.applying') : $t('selfupdate.table.applyRestart') }}
                </FaButton>
              </td>
            </tr>
          </tbody>
        </table>
      </YdTableFrame>
    </YdTablePage>
  </div>
</template>
