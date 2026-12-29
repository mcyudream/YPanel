<script setup lang="ts">
import type { AppearanceProfile, AppearanceSettings, AppearanceTheme, BackgroundKind } from '@/api/modules/appearance'
import { usePreferredDark } from '@vueuse/core'
import { useWebOS } from '@yudream/yudream-webos-vue'
import { useI18n } from 'vue-i18n'
import { useAppearanceStore } from '@/store/modules/appearance'
import { appearanceColor, appearanceCSSLimit, appearanceImageLimit, appearanceImageLink, appearanceRecoveryLink, copyAppearance, defaultAppearance } from '@/utils/appearance'
import { wallpapers } from '@/views/desktop/wallpapers'
import Backdrop from './Backdrop.vue'
import ColorField from './ColorField.vue'

const props = defineProps<{ inWindow?: boolean }>()
const emit = defineEmits<{ cancel: [] }>()
const { t } = useI18n()
const appearance = useAppearanceStore()
const route = useRoute()
const account = useAppAccountStore()
const os = useWebOS()
const preferredDark = usePreferredDark()
const themes: AppearanceTheme[] = ['default', 'light', 'dark', 'system']
const themeIcons = ['i-lucide:panels-top-left', 'i-lucide:sun', 'i-lucide:moon', 'i-lucide:monitor']
const kinds: BackgroundKind[] = ['default', 'color', 'gradient', 'preset', 'upload', 'url']
const surfaces = ['bar', 'sidebar', 'panel', 'window'] as const
const accents = ['#2563eb', '#0f766e', '#7c3aed', '#be185d', '#c2410c', '#475569']
const kindOptions = computed(() => kinds.map(value => ({ label: t(`appearance.background.${value}`), value })))
const fitOptions = computed(() => ['cover', 'contain'].map(value => ({ label: t(`appearance.${value}`), value })))
const form = ref(defaultAppearance())
const isImage = computed(() => ['url', 'upload', 'preset'].includes(form.value.background.kind))
const backgroundColor = ref('#cbdcf0')
const endColor = ref('#485d88')
const angle = ref(145)
const imageLink = ref('')
const preset = ref(wallpapers[0].id)
const file = shallowRef<File>()
const fileURL = ref('')
const fileInput = useTemplateRef<HTMLInputElement>('fileInput')
const revision = ref<number>()
const base = ref('')
const error = ref('')
const conflict = ref(false)
const validatingImage = ref(false)
const previewingCSS = ref(false)
const showCSS = ref(false)
const recoveryURL = computed(() => appearanceRecoveryLink(!appearance.recovery))
const legacy = shallowRef<Partial<typeof os.settings>>()
let fileSelection = 0
let cssPreviewTimer: ReturnType<typeof setTimeout> | undefined

const cssBytes = computed(() => new TextEncoder().encode(form.value.customCSS).length)

const draft = computed<AppearanceSettings>(() => {
  const settings = copyAppearance(form.value)
  const kind = settings.background.kind
  settings.background = { kind }
  if (kind === 'color' || kind === 'gradient') {
    settings.background.color = backgroundColor.value.trim().toLowerCase()
    if (kind === 'gradient') {
      settings.background.endColor = endColor.value.trim().toLowerCase()
      settings.background.angle = angle.value
    }
  }
  if (isImage.value) {
    settings.background.fit = form.value.background.fit ?? 'cover'
    if (kind === 'url') {
      settings.background.value = imageLink.value.trim()
    }
    else if (kind === 'preset') {
      settings.background.value = preset.value
    }
  }
  settings.accent = settings.accent.trim().toLowerCase()
  return settings
})

const dirty = computed(() => revision.value !== undefined && (JSON.stringify(draft.value) !== base.value || !!file.value))
const previewImage = computed(() => fileURL.value || appearance.uploadURL)
const previewDark = computed(() => {
  const theme = draft.value.theme
  const followsSystem = theme === 'system' || (theme === 'default' && route.name === 'desktop')
  return theme === 'dark' || (followsSystem && preferredDark.value)
})

function clearFile() {
  fileSelection++
  validatingImage.value = false
  if (fileURL.value) {
    URL.revokeObjectURL(fileURL.value)
  }
  fileURL.value = ''
  file.value = undefined
}

function stopCSSPreview() {
  clearTimeout(cssPreviewTimer)
  previewingCSS.value = false
}

function useSettings(settings: AppearanceSettings) {
  form.value = copyAppearance(settings)
  const { background } = settings
  backgroundColor.value = background.color ?? '#cbdcf0'
  endColor.value = background.endColor ?? '#485d88'
  angle.value = background.angle ?? (background.kind === 'gradient' ? 0 : 145)
  preset.value = background.kind === 'preset' ? (background.value ?? wallpapers[0].id) : wallpapers[0].id
  imageLink.value = background.kind === 'url' ? (background.value ?? '') : ''
  error.value = ''
  conflict.value = false
  stopCSSPreview()
  clearFile()
}

function loadForm(profile: AppearanceProfile) {
  useSettings(profile.settings)
  revision.value = profile.revision
  base.value = JSON.stringify(draft.value)
  showCSS.value ||= profile.settings.cssEnabled
}

watch(() => appearance.profile, (profile) => {
  if (!profile) {
    useSettings(defaultAppearance())
    revision.value = undefined
  }
  else if (revision.value === undefined) {
    loadForm(profile)
  }
}, { immediate: true })

watchEffect(() => {
  if (!dirty.value && !previewingCSS.value) {
    appearance.preview = undefined
    return
  }
  const settings = draft.value
  const saved = appearance.profile?.settings
  appearance.preview = {
    settings: previewingCSS.value
      ? { ...settings, cssEnabled: true }
      : {
          ...settings,
          cssEnabled: settings.cssEnabled && !!saved?.cssEnabled,
          customCSS: saved?.customCSS ?? '',
        },
    uploadURL: settings.background.kind === 'upload' ? previewImage.value : undefined,
  }
})

async function reload() {
  await appearance.reload()
  if (appearance.profile && !appearance.readFailed) {
    loadForm(appearance.profile)
  }
}

async function selectImage(event: Event) {
  const input = event.currentTarget as HTMLInputElement
  const chosen = input.files?.[0]
  input.value = ''
  if (!chosen) {
    return
  }
  const selection = ++fileSelection
  if (chosen.size === 0 || chosen.size > appearanceImageLimit || (chosen.type && !['image/png', 'image/jpeg', 'image/webp'].includes(chosen.type))) {
    validatingImage.value = false
    error.value = t('appearance.imageHelp')
    return
  }
  const url = URL.createObjectURL(chosen)
  const image = new Image()
  image.src = url
  validatingImage.value = true
  let keepURL = false
  try {
    await image.decode()
    if (selection !== fileSelection) {
      return
    }
    if (image.naturalWidth > 8192 || image.naturalHeight > 8192 || image.naturalWidth * image.naturalHeight > 24000000) {
      error.value = t('appearance.imageDimensions')
      return
    }
    clearFile()
    file.value = chosen
    fileURL.value = url
    keepURL = true
    error.value = ''
  }
  catch {
    if (selection === fileSelection) {
      error.value = t('appearance.imageInvalid')
    }
  }
  finally {
    if (selection === fileSelection) {
      validatingImage.value = false
    }
    if (!keepURL) {
      URL.revokeObjectURL(url)
    }
  }
}

function validate(): string {
  const { accent, background } = draft.value
  if (accent && !appearanceColor.test(accent)) {
    return t('appearance.invalidColor')
  }
  if ((background.kind === 'color' || background.kind === 'gradient') && !appearanceColor.test(background.color ?? '')) {
    return t('appearance.invalidColor')
  }
  if (background.kind === 'gradient' && !appearanceColor.test(background.endColor ?? '')) {
    return t('appearance.invalidColor')
  }
  if (background.kind === 'url' && !appearanceImageLink(background.value)) {
    return t('appearance.invalidURL')
  }
  if (background.kind === 'upload' && !file.value && !appearance.profile?.imageVersion) {
    return t('appearance.chooseImage')
  }
  if (cssBytes.value > appearanceCSSLimit || form.value.customCSS.includes(String.fromCharCode(0))) {
    return t('appearance.cssLimit')
  }
  return ''
}

async function save() {
  error.value = validate()
  if (error.value || revision.value === undefined || !dirty.value) {
    return
  }
  try {
    const upload = draft.value.background.kind === 'upload' ? file.value : undefined
    const saved = await appearance.save(draft.value, revision.value, upload)
    if (saved && appearance.profile) {
      loadForm(appearance.profile)
      useFaToast().success(t('appearance.saved'))
    }
  }
  catch (err) {
    const response = err as { code?: number, message?: string }
    conflict.value = response.code === 1003
    error.value = conflict.value ? t('appearance.conflict') : (response.message || t('appearance.saveFailed'))
  }
}

function toggleCSSPreview() {
  if (previewingCSS.value) {
    stopCSSPreview()
  }
  else {
    previewingCSS.value = true
    cssPreviewTimer = setTimeout(stopCSSPreview, 15000)
  }
}

function onEscape(event: KeyboardEvent) {
  if (event.key === 'Escape' && previewingCSS.value) {
    event.stopImmediatePropagation()
    stopCSSPreview()
  }
}

function importLegacy() {
  const value = legacy.value
  if (!value) {
    return
  }
  if (value.mode && themes.includes(value.mode)) {
    form.value.theme = value.mode
  }
  if (value.accent && appearanceColor.test(value.accent)) {
    form.value.accent = value.accent
  }
  const src = value.wallpaper?.src
  const known = wallpapers.find(item => item.src === src)
  if (known) {
    preset.value = known.id
    form.value.background.kind = 'preset'
  }
  else if (src && appearanceImageLink(src)) {
    imageLink.value = src
    form.value.background.kind = 'url'
  }
}

onMounted(async () => {
  window.addEventListener('keydown', onEscape, true)
  if (props.inWindow) {
    legacy.value = await os.persist.get<Partial<typeof os.settings>>('system').catch(() => null) ?? undefined
  }
})

onBeforeUnmount(() => {
  window.removeEventListener('keydown', onEscape, true)
  stopCSSPreview()
  clearFile()
  appearance.preview = undefined
})
</script>

<template>
  <div class="yd-appearance-editor text-sm text-foreground flex flex-1 flex-col min-h-0 min-w-0" :class="{ 'is-window': inWindow }">
    <div v-if="!appearance.profile" class="p-5 flex gap-3 items-center" role="status">
      <span>{{ t(appearance.readFailed ? 'appearance.loadFailed' : 'appearance.loading') }}</span>
      <FaButton v-if="appearance.readFailed" type="button" variant="outline" size="sm" @click="reload">
        {{ t('appearance.reload') }}
      </FaButton>
    </div>
    <form v-else class="flex flex-1 flex-col min-h-0 min-w-0" @submit.prevent="save">
      <div class="appearance-scroll flex-1 min-h-0 overflow-y-auto">
        <div class="appearance-grid">
          <aside class="appearance-preview">
            <div class="preview-art" :class="{ 'is-dark': previewDark }" :style="{ '--preview-accent': draft.accent || '#2563eb', '--preview-opacity': draft.opacity.panel / 100 }">
              <Backdrop :background="draft.background" :upload-url="previewImage" />
              <div class="preview-frame" :class="{ 'is-glass': draft.glass }" aria-hidden="true">
                <div class="preview-toolbar">
                  <i /><i /><i />
                </div>
                <div class="preview-content">
                  <div class="preview-sidebar">
                    <i /><i /><i />
                  </div>
                  <div class="preview-table">
                    <i /><i /><i />
                  </div>
                </div>
              </div>
            </div>
            <div class="mt-3 flex gap-2 items-start">
              <FaIcon name="i-lucide:user-round" class="text-muted-foreground mt-0.5 shrink-0 size-4" />
              <div class="min-w-0">
                <p class="font-medium break-words">
                  {{ account.account }}
                </p>
                <p class="text-xs text-muted-foreground">
                  {{ t('appearance.accountSync') }}
                </p>
              </div>
            </div>
            <div v-if="appearance.recovery" class="text-xs text-muted-foreground mt-3 space-y-2">
              <p>{{ t('appearance.recovering') }}</p>
              <a :href="recoveryURL" class="text-primary underline underline-offset-2">{{ t('appearance.exitRecovery') }}</a>
            </div>
          </aside>

          <div class="appearance-options min-w-0 space-y-5">
            <section class="space-y-3">
              <h3 class="font-semibold">
                {{ t('appearance.themeLabel') }}
              </h3>
              <div class="appearance-themes gap-1.5 grid grid-cols-2">
                <FaButton v-for="(mode, index) in themes" :key="mode" type="button" size="sm" :variant="form.theme === mode ? 'secondary' : 'outline'" :aria-pressed="form.theme === mode" class="px-1.5 gap-1 min-w-0" @click="form.theme = mode">
                  <FaIcon :name="themeIcons[index]" class="shrink-0 size-4" />
                  <span class="truncate">{{ t(`appearance.theme.${mode}`) }}</span>
                </FaButton>
              </div>
              <div class="flex flex-wrap gap-2 items-center justify-between">
                <p class="text-muted-foreground">
                  {{ t('appearance.accent') }}
                </p>
                <FaButton type="button" variant="ghost" size="sm" :disabled="!form.accent" @click="form.accent = ''">
                  {{ t('appearance.defaultColor') }}
                </FaButton>
              </div>
              <div class="flex flex-wrap gap-x-3 gap-y-2 items-center">
                <div class="flex flex-wrap gap-1.5">
                  <FaButton v-for="accent in accents" :key="accent" type="button" variant="outline" size="icon-sm" :style="{ '--swatch': accent }" :title="accent.toUpperCase()" :aria-label="t('appearance.chooseColor', { color: accent.toUpperCase() })" :aria-pressed="form.accent === accent" class="swatch p-0 rounded-full! size-7!" @click="form.accent = accent">
                    <FaIcon v-if="form.accent === accent" name="i-lucide:check" class="text-white size-4" />
                  </FaButton>
                </div>
                <ColorField v-model="form.accent" :label="t('appearance.accent')" />
              </div>
            </section>

            <section class="appearance-section space-y-3">
              <div class="flex flex-wrap gap-2 items-center justify-between">
                <h3 class="font-semibold">
                  {{ t('appearance.backgroundLabel') }}
                </h3>
                <YdSelect :model-value="form.background.kind" :options="kindOptions" button-class="w-40" @update:model-value="form.background.kind = $event as BackgroundKind" />
              </div>
              <div v-if="form.background.kind === 'color' || form.background.kind === 'gradient'" class="flex flex-wrap gap-3">
                <div class="space-y-1">
                  <p class="text-xs text-muted-foreground">
                    {{ t('appearance.backgroundColor') }}
                  </p>
                  <ColorField v-model="backgroundColor" :label="t('appearance.backgroundColor')" fallback="#cbdcf0" />
                </div>
                <div v-if="form.background.kind === 'gradient'" class="space-y-1">
                  <p class="text-xs text-muted-foreground">
                    {{ t('appearance.endColor') }}
                  </p>
                  <ColorField v-model="endColor" :label="t('appearance.endColor')" fallback="#485d88" />
                </div>
              </div>
              <div v-if="form.background.kind === 'gradient'" class="space-y-1.5" role="group" :aria-label="t('appearance.angle')">
                <div class="text-xs text-muted-foreground flex justify-between">
                  <span>{{ t('appearance.angle') }}</span>{{ angle }}°
                </div>
                <FaSlider :model-value="[angle]" :max="360" :aria-label="t('appearance.angle')" @update:model-value="angle = $event?.[0] ?? 0" />
              </div>
              <div v-if="form.background.kind === 'preset'" class="wallpaper-grid gap-2 grid">
                <FaButton v-for="wallpaper in wallpapers" :key="wallpaper.id" type="button" variant="outline" class="wallpaper-option min-w-0 aspect-video relative overflow-hidden p-0! h-auto!" :aria-label="wallpaper.name" :title="wallpaper.name" :aria-pressed="wallpaper.id === preset" @click="preset = wallpaper.id">
                  <img :src="wallpaper.src" alt="" class="size-full inset-0 absolute object-cover">
                  <span v-if="wallpaper.id === preset" class="text-primary-foreground rounded-full bg-primary flex-center size-5 right-1 top-1 absolute"><FaIcon name="i-lucide:check" class="size-3" /></span>
                </FaButton>
              </div>
              <div v-if="form.background.kind === 'upload'" class="space-y-1.5">
                <input ref="fileInput" type="file" accept="image/png,image/jpeg,image/webp" hidden @change="selectImage">
                <div class="flex gap-2 items-center">
                  <FaButton type="button" variant="outline" size="sm" :loading="validatingImage" @click="fileInput?.click()">
                    <FaIcon name="i-lucide:upload" class="size-4" />{{ t('appearance.chooseImage') }}
                  </FaButton>
                  <span v-if="file || appearance.profile.imageVersion" class="text-xs text-muted-foreground min-w-0 truncate">{{ file?.name ?? t('appearance.imageSaved') }}</span>
                </div>
                <p class="text-xs text-muted-foreground">
                  {{ t(appearance.imageFailed ? 'appearance.imageLoadFailed' : 'appearance.imageHelp') }}
                </p>
              </div>
              <FaInput v-if="form.background.kind === 'url'" v-model="imageLink" type="url" class="w-full!" :aria-label="t('appearance.background.url')" placeholder="https://example.com/wallpaper.jpg" maxlength="2048" />
              <div v-if="isImage" class="flex flex-wrap gap-2 items-center">
                <span class="text-xs text-muted-foreground">{{ t('appearance.fit') }}</span>
                <YdSelect :model-value="form.background.fit ?? 'cover'" :options="fitOptions" @update:model-value="form.background.fit = $event === 'contain' ? 'contain' : 'cover'" />
              </div>
            </section>

            <section class="appearance-section space-y-3">
              <h3 class="font-semibold">
                {{ t('appearance.material') }}
              </h3>
              <div class="flex gap-2 items-center justify-between">
                <label for="appearance-glass">{{ t('appearance.glass') }}</label>
                <FaSwitch id="appearance-glass" v-model="form.glass" :aria-label="t('appearance.glass')" />
              </div>
              <div class="appearance-opacity-grid gap-3 grid grid-cols-1">
                <div v-for="surface in surfaces" :key="surface" class="space-y-1.5" role="group" :aria-label="t(`appearance.opacity.${surface}`)">
                  <div class="text-xs text-muted-foreground flex justify-between">
                    <span>{{ t(`appearance.opacity.${surface}`) }}</span>{{ form.opacity[surface] }}%
                  </div>
                  <FaSlider :model-value="[form.opacity[surface]]" :aria-label="t(`appearance.opacity.${surface}`)" @update:model-value="form.opacity[surface] = $event?.[0] ?? 100" />
                </div>
              </div>
              <div class="pt-2 flex gap-2 items-center justify-between">
                <label for="appearance-tabbar">{{ t('appearance.tabbar') }}</label>
                <FaSwitch id="appearance-tabbar" v-model="form.tabbar" :aria-label="t('appearance.tabbar')" />
              </div>
            </section>

            <section class="appearance-section space-y-3">
              <FaButton type="button" variant="ghost" size="sm" class="w-full justify-between px-0!" :aria-expanded="showCSS" @click="showCSS = !showCSS">
                <span class="font-semibold">{{ t('appearance.css') }}</span>
                <FaIcon :name="showCSS ? 'i-lucide:chevron-up' : 'i-lucide:chevron-down'" class="text-muted-foreground size-4" />
              </FaButton>
              <template v-if="showCSS">
                <div class="flex gap-3 items-center justify-between">
                  <label for="appearance-css-enabled">{{ t('appearance.enableCSS') }}</label>
                  <FaSwitch id="appearance-css-enabled" v-model="form.cssEnabled" :aria-label="t('appearance.enableCSS')" />
                </div>
                <FaTextarea v-model="form.customCSS" class="w-full" input-class="font-mono text-xs min-h-30" rows="6" maxlength="32768" spellcheck="false" :aria-label="t('appearance.css')" placeholder=".yd-table-toolbar { border-radius: 8px; }" />
                <div class="text-xs text-muted-foreground flex flex-wrap gap-2 items-center justify-between">
                  <span>{{ (cssBytes / 1024).toFixed(1) }} / 32 KiB</span>
                  <a :href="recoveryURL" class="text-primary underline underline-offset-2">{{ t(appearance.recovery ? 'appearance.exitRecovery' : 'appearance.recovery') }}</a>
                </div>
                <div class="flex flex-wrap gap-2 items-center">
                  <FaButton type="button" size="sm" variant="outline" :disabled="appearance.recovery || !form.customCSS.trim() || cssBytes > appearanceCSSLimit" @click="toggleCSSPreview">
                    {{ t(previewingCSS ? 'appearance.stopCSSPreview' : 'appearance.previewCSS') }}
                  </FaButton>
                  <span v-if="previewingCSS" class="text-xs text-muted-foreground">{{ t('appearance.cssPreviewTime') }}</span>
                </div>
              </template>
            </section>
          </div>
        </div>
      </div>

      <footer class="appearance-footer px-4 py-3 border-t bg-background shrink-0 space-y-2">
        <div v-if="error || appearance.readFailed" class="text-xs text-destructive flex flex-wrap gap-2 items-center" role="alert">
          {{ appearance.readFailed ? t('appearance.loadFailed') : error }}
          <FaButton v-if="conflict || appearance.readFailed" type="button" variant="outline" size="sm" @click="reload">
            {{ t('appearance.reload') }}
          </FaButton>
        </div>
        <div class="flex flex-wrap gap-2 items-center justify-between">
          <div class="flex flex-wrap gap-1 items-center">
            <FaButton type="button" variant="ghost" size="sm" :disabled="appearance.saving" @click="useSettings(defaultAppearance())">
              {{ t('appearance.reset') }}
            </FaButton>
            <FaButton v-if="legacy && appearance.profile.revision === 0" type="button" variant="ghost" size="sm" @click="importLegacy">
              {{ t('appearance.importLegacy') }}
            </FaButton>
          </div>
          <div class="ms-auto flex gap-2">
            <FaButton type="button" variant="outline" size="sm" :disabled="appearance.saving" @click="inWindow ? loadForm(appearance.profile) : emit('cancel')">
              {{ t('common.cancel') }}
            </FaButton>
            <FaButton type="submit" size="sm" :loading="appearance.saving" :disabled="!dirty || appearance.loading || validatingImage || conflict">
              {{ t('common.save') }}
            </FaButton>
          </div>
        </div>
      </footer>
    </form>
  </div>
</template>

<style scoped>
.yd-appearance-editor {
  container-type: inline-size;
}

.appearance-scroll {
  max-height: min(70dvh, 45rem);
  overscroll-behavior: contain;
}

.is-window .appearance-scroll {
  max-height: none;
}

.appearance-grid {
  display: grid;
  gap: 1.25rem;
  padding: 1rem;
}

.appearance-section {
  padding-top: 1rem;
  border-top: 1px solid oklch(var(--border));
}

.preview-art {
  position: relative;
  display: grid;
  min-height: 7rem;
  aspect-ratio: 16 / 10;
  padding: 14%;
  overflow: hidden;
  background-color: oklch(var(--muted));
  border: 1px solid oklch(var(--border));
  border-radius: var(--radius);

  --preview-base: white;
  --preview-line: rgb(15 23 42 / 14%);
}

.preview-art.is-dark {
  --preview-base: #202637;
  --preview-line: rgb(255 255 255 / 16%);
}

.preview-frame {
  position: relative;
  display: grid;
  grid-template-rows: 23% 1fr;
  min-width: 0;
  overflow: hidden;
  background-color: color-mix(in srgb, var(--preview-base) calc(var(--preview-opacity) * 100%), transparent);
  border: 1px solid var(--preview-line);
  border-radius: 8px;
  box-shadow: 0 8px 24px rgb(0 0 0 / 18%);
}

.preview-frame.is-glass {
  backdrop-filter: blur(10px) saturate(1.25);
}

.preview-toolbar {
  display: flex;
  gap: 4px;
  align-items: center;
  padding-inline: 7%;
  border-bottom: 1px solid var(--preview-line);
}

.preview-toolbar i {
  width: 4px;
  height: 4px;
  background: var(--preview-line);
  border-radius: 50%;
}

.preview-toolbar i:first-child {
  background: var(--preview-accent);
}

.preview-content {
  display: grid;
  grid-template-columns: 23% 1fr;
  min-height: 0;
}

.preview-sidebar,
.preview-table {
  display: grid;
  gap: 16%;
  align-content: center;
  padding: 12%;
}

.preview-sidebar {
  border-inline-end: 1px solid var(--preview-line);
}

.preview-content i {
  height: 3px;
  background: var(--preview-line);
  border-radius: 2px;
}

.preview-sidebar i:first-child {
  background: var(--preview-accent);
}

.wallpaper-grid {
  grid-template-columns: repeat(auto-fit, minmax(min(100%, 4.25rem), 1fr));
}

.wallpaper-option[aria-pressed="true"] {
  outline: 2px solid oklch(var(--primary));
  outline-offset: 1px;
}

.swatch {
  background: var(--swatch);
}

.swatch:hover {
  background: color-mix(in srgb, var(--swatch) 85%, white);
}

@container (width >= 36rem) {
  .appearance-grid {
    grid-template-columns: minmax(10rem, 0.65fr) minmax(0, 1.35fr);
    gap: 1.5rem;
    padding: 1.25rem;
  }

  .appearance-preview {
    position: sticky;
    top: 0;
    align-self: start;
  }
}

@container (width < 28rem) {
  .preview-art {
    max-height: 9rem;
    aspect-ratio: auto;
    padding: 1rem 25%;
  }
}

@container (width >= 28rem) {
  .appearance-themes {
    grid-template-columns: repeat(4, minmax(0, 1fr));
  }

  .appearance-opacity-grid {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
}

@media (width < 640px) {
  .yd-appearance-editor:not(.is-window) .appearance-scroll {
    max-height: none;
  }
}
</style>
