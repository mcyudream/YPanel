import type { AppearanceProfile, AppearanceSettings } from '@/api/modules/appearance'
import appearanceApi from '@/api/modules/appearance'
import { copyAppearance, defaultAppearance } from '@/utils/appearance'

interface AppearancePreview {
  settings: AppearanceSettings
  uploadURL?: string
}

export const useAppearanceStore = defineStore('appearance', () => {
  const account = useAppAccountStore()
  const recovery = new URLSearchParams(window.location.search).get('appearance') === 'default'
  const profile = shallowRef<AppearanceProfile>()
  const preview = shallowRef<AppearancePreview>()
  const uploadURL = ref('')
  const loading = ref(false)
  const saving = ref(false)
  const readFailed = ref(false)
  const imageFailed = ref(false)
  const defaults = defaultAppearance()

  const active = computed(() => recovery ? defaults : (preview.value?.settings ?? profile.value?.settings ?? defaults))
  const activeUpload = computed(() => recovery ? '' : (preview.value?.uploadURL ?? uploadURL.value))
  const tabbar = computed(() => !recovery && !!profile.value?.settings.tabbar)
  const ready = computed(() => profile.value !== undefined && !loading.value && !saving.value)

  let session = new AbortController()
  let imageRequest = 0

  function setUpload(blob?: Blob) {
    if (uploadURL.value) {
      URL.revokeObjectURL(uploadURL.value)
    }
    uploadURL.value = blob ? URL.createObjectURL(blob) : ''
  }

  function setProfile(next: AppearanceProfile, token: string, signal: AbortSignal, image?: File) {
    const priorVersion = profile.value?.imageVersion
    profile.value = next
    if (recovery || !next.imageVersion) {
      imageRequest++
      imageFailed.value = false
      setUpload()
      return
    }
    if (priorVersion === next.imageVersion && uploadURL.value) {
      return
    }
    const request = ++imageRequest
    imageFailed.value = false
    setUpload(image)
    if (!image) {
      appearanceApi.image(token, signal, next.imageVersion).then((blob) => {
        if (!signal.aborted && account.token === token && request === imageRequest) {
          setUpload(blob)
        }
      }).catch(() => {
        if (!signal.aborted && account.token === token && request === imageRequest) {
          imageFailed.value = true
        }
      })
    }
  }

  async function reload() {
    if (!account.userId || !account.token || loading.value || saving.value) {
      return
    }
    const signal = session.signal
    const token = account.token
    loading.value = true
    readFailed.value = false
    try {
      const next = await appearanceApi.get(token, signal)
      if (!signal.aborted && account.token === token) {
        setProfile(next, token, signal)
      }
    }
    catch {
      if (!signal.aborted && account.token === token) {
        readFailed.value = true
      }
    }
    finally {
      if (!signal.aborted) {
        loading.value = false
      }
    }
  }

  async function save(settings: AppearanceSettings, revision: number, image?: File) {
    if (!ready.value || !account.userId || !account.token) {
      return false
    }
    const signal = session.signal
    const token = account.token
    saving.value = true
    try {
      const next = await appearanceApi.save(token, signal, settings, revision, image)
      if (signal.aborted || account.token !== token) {
        return false
      }
      setProfile(next, token, signal, image)
      return true
    }
    finally {
      if (!signal.aborted) {
        saving.value = false
      }
    }
  }

  async function update(changes: Partial<Pick<AppearanceSettings, 'theme' | 'tabbar'>>) {
    const current = profile.value
    if (!current) {
      return false
    }
    return save({ ...copyAppearance(current.settings), ...changes }, current.revision)
  }

  watch([() => account.userId, () => account.token], () => {
    session.abort()
    session = new AbortController()
    profile.value = undefined
    preview.value = undefined
    setUpload()
    imageFailed.value = false
    readFailed.value = false
    loading.value = false
    saving.value = false
    void reload()
  }, { immediate: true })

  onScopeDispose(() => {
    session.abort()
    setUpload()
  })

  return { recovery, profile, preview, uploadURL, active, activeUpload, tabbar, ready, loading, saving, readFailed, imageFailed, reload, save, update }
})
