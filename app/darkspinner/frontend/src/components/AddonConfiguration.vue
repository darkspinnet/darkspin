<script setup>
import { computed, onMounted, ref } from 'vue'
import { ChevronRight, FolderOpen, RefreshCw } from '@lucide/vue'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { Card } from '@/components/ui/card'
import { GetAddonConfiguration, SaveAddonConfiguration, ScanAddonPaths } from '../platform'
import AddonPaths from './AddonPaths.vue'

const addons = [
  { key:'isSporeEnabled', title:'Spore', source:'sporePath', description:'Spore creatures, editor and emotes' },
  { key:'isPalaceEnabled', title:"DB's Palace", source:'dataPath', description:'Experimental build 127 map. Can appear when replaying completed campaign missions. Use the warp command to choose it for your next replay with a fresh random seed.' },
]
const config = ref(null)
const preference = ref(null)
const selectedKey = ref('')
const isBusy = ref(false)
const isFailed = ref(false)
const isEditingPaths = ref(false)
const isInactive = ref(false)
const detected = computed(() => addons.filter(item => config.value?.[item.source]))
const selected = computed(() => detected.value.find(item => item.key === selectedKey.value) || detected.value[0])

function availablePreferences(result) {
  const next = { ...result.preference }
  for (const item of addons) {
    if (!result[item.source]) next[item.key] = false
  }
  return next
}

function toggle(item) {
  if (isBusy.value) return
  selectedKey.value = item.key
  preference.value[item.key] = !preference.value[item.key]
  void configure('save')
}

async function configure(action, paths) {
  if (isBusy.value) return
  isBusy.value = true
  isFailed.value = false
  try {
    let req = preference.value
    let isSaving = action !== 'load'
    if (action === 'scan') {
      const scan = await ScanAddonPaths({ ...req, sourcePaths:paths })
      req = availablePreferences(scan)
      isSaving = isInactive.value || scan.dataPath !== config.value.dataPath || scan.sporePath !== config.value.sporePath ||
        JSON.stringify(req.sourcePaths) !== JSON.stringify(config.value.preference.sourcePaths) ||
        addons.some(item => req[item.key] !== config.value.preference[item.key])
    }
    const result = isSaving ? await SaveAddonConfiguration(req) : await GetAddonConfiguration()
    config.value = result
    preference.value = availablePreferences(result)
    isInactive.value = !result.isActive && addons.some(item => result.preference[item.key])
    selectedKey.value = selected.value?.key || ''
  } catch {
    if (config.value) {
      // The server may have restarted after writing preferences but before replying.
      try { config.value = await GetAddonConfiguration() } catch { /* Keep the last confirmed selection. */ }
      preference.value = availablePreferences(config.value)
      isInactive.value = !config.value.isActive && addons.some(item => config.value.preference[item.key])
    }
    isFailed.value = true
  } finally {
    isBusy.value = false
  }
}
onMounted(() => configure('load'))
</script>

<template>
  <Card class="management-card addon-panel">
    <div class="panes">
      <div class="tools">
        <Button variant="outline" size="sm" :disabled="isBusy || !config" @click="isFailed = false; isEditingPaths = true">
          <FolderOpen />{{ $t('Paths') }}
        </Button>
        <Button variant="outline" size="sm" :disabled="isBusy" @click="config ? configure('scan', preference.sourcePaths) : configure('load')">
          <RefreshCw :class="{ 'animate-spin':isBusy }" />{{ $t('Rescan') }}
        </Button>
      </div>
      <ul v-if="selected" :aria-label="$t('Addons')">
        <li v-for="item in detected" :key="item.key" :class="{ current:selected.key === item.key }">
          <Checkbox :model-value="preference[item.key]" :aria-label="$t(item.title)" :disabled="isBusy"
            @update:model-value="toggle(item)" />
          <button type="button" :aria-pressed="selected.key === item.key" @click="selectedKey = item.key">
            {{ $t(item.title) }} <ChevronRight :size="16" />
          </button>
        </li>
      </ul>
      <section v-if="selected" :key="selected.key">
        <div class="heading">
          <strong>{{ $t(selected.title) }}</strong>
          <button type="button" role="switch" :aria-label="$t(selected.title)" :aria-checked="preference[selected.key]"
            :class="{ enabled:preference[selected.key] }" :disabled="isBusy"
            @click="toggle(selected)">
            {{ $t(preference[selected.key] ? 'Enabled' : 'Disabled') }}
          </button>
        </div>
        <p>{{ $t(selected.description) }}</p>
        <code v-if="selected.key === 'isPalaceEnabled'">/warp tnx173_3_127</code>
        <div class="source">
          <p :title="config[selected.source]">{{ config[selected.source] }}</p>
        </div>
        <p v-if="selected.key === 'isSporeEnabled'">{{ $t('With Spore enabled, select a local Crogenitor and choose Actions → Bind Spore creatures.') }}</p>
      </section>
      <section v-else-if="config" class="empty"><p>{{ $t('No addons found. Open Paths to add a folder, then rescan.') }}</p></section>
    </div>
    <p v-if="isFailed && !isEditingPaths" role="alert">{{ $t('Could not load or save addons. Close game clients and check the source folders and cache permissions.') }}</p>
    <p v-else-if="isInactive" role="alert">{{ $t('Some addons are inactive. Check the source folders and rescan when the local server is online.') }}</p>
    <p v-if="config && isBusy" class="sr-only" role="status">{{ $t('SAVING...') }}</p>
    <AddonPaths v-if="isEditingPaths" :config="config" :is-busy="isBusy" :is-failed="isFailed"
      @scan="configure('scan', $event)" @close="isEditingPaths = false; isFailed = false" />
  </Card>
</template>

<style scoped>
.addon-panel { display:flex; flex-direction:column; height:100%; min-width:0; gap:10px; }
.heading, li, li button { display:flex; align-items:center; gap:10px; }
.panes { flex:1; min-height:0; display:grid; grid-template-columns:minmax(205px,35%) minmax(0,1fr); grid-template-rows:auto minmax(0,1fr); gap:10px 18px; }
.tools { display:grid; grid-template-columns:repeat(2,minmax(0,1fr)); gap:8px; }
.tools button { padding-inline:6px; }
ul { min-height:0; overflow-y:auto; overscroll-behavior:contain; display:flex; flex-direction:column; gap:4px; }
li { flex:none; padding:0 10px; border:1px solid transparent; border-radius:6px; font-size:13px; }
li:hover { background:var(--muted); }
li.current { background:color-mix(in srgb,var(--primary) 10%,transparent); border-color:color-mix(in srgb,var(--primary) 45%,transparent); }
li button { min-height:38px; flex:1; text-align:left; justify-content:space-between; cursor:pointer; }
li svg { opacity:.5; flex-shrink:0; }
li.current svg, .enabled, code { color:var(--primary); opacity:1; }
section { grid-column:2; grid-row:1 / -1; min-width:0; display:flex; flex-direction:column; gap:10px; border-left:1px solid var(--border); padding-left:18px; }
.heading { justify-content:space-between; flex-wrap:wrap; }
.heading button, p, .source, code { font-size:12px; overflow-wrap:anywhere; }
p, .heading button:not(.enabled) { color:var(--muted-foreground); }
.heading button { min-height:28px; padding:0 6px; border-radius:4px; cursor:pointer; }
.heading button:hover:not(:disabled), .heading button:focus-visible { text-decoration:underline; }
.heading button:disabled { cursor:default; opacity:.5; }
.source { display:grid; gap:4px; }
.source p { overflow:hidden; display:-webkit-box; -webkit-box-orient:vertical; -webkit-line-clamp:2; }
.empty { justify-content:center; text-align:center; }
[role="alert"] { color:#ff9b8c; }
@media(max-width:620px), (max-height:480px) {
  .addon-panel { padding:10px; }
  .panes { gap:6px 10px; grid-template-columns:minmax(174px,36%) minmax(0,1fr); }
  section { gap:5px; padding-left:10px; }
  .source p { -webkit-line-clamp:1; }
}
</style>
