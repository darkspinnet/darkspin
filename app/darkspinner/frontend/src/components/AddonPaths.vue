<script setup>
import { computed, ref } from 'vue'
import { Folder, FolderOpen, Plus, X } from '@lucide/vue'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { DialogTitle } from '@/components/ui/dialog'
import LauncherDialog from './LauncherDialog.vue'
import { BrowseAddonDirectory, OpenAddonFolder } from '../platform'

const props = defineProps({ config:Object, isBusy:Boolean, isFailed:Boolean })
const emit = defineEmits(['close', 'scan'])
const paths = computed(() => props.config.preference.sourcePaths)
const directory = ref(null)
const address = ref('')
const isReading = ref(false)
const isUnavailable = ref(false)

async function browse(path) {
  if (isReading.value) return
  isReading.value = true
  isUnavailable.value = false
  try {
    if (path === null) {
      await OpenAddonFolder()
      return
    }
    directory.value = await BrowseAddonDirectory(path)
    address.value = directory.value.path
  } catch {
    isUnavailable.value = true
  } finally {
    isReading.value = false
  }
}

async function addFolder() {
  await browse(address.value)
  if (isUnavailable.value || !directory.value) return
  const path = directory.value.path
  const existing = [...paths.value, props.config.automaticPath, props.config.addonPath]
  if (!existing.some(root => root.toLowerCase() === path.toLowerCase())) emit('scan', [...paths.value, path])
  directory.value = null
}
</script>

<template>
  <LauncherDialog :width="650" :is-dismissible="!isBusy && !isReading" @close="emit('close')">
    <div class="paths">
      <DialogTitle>{{ $t('Paths') }}</DialogTitle>
      <template v-if="!directory">
        <p>{{ $t('Choose installation or Data folders to scan for addons.') }}</p>
        <ul v-if="config.automaticPath || paths.length">
          <li v-if="config.automaticPath">
            <Folder /><span>{{ config.automaticPath }}</span><small>{{ $t('Automatic') }}</small>
          </li>
          <li v-for="(path, index) in paths" :key="path">
            <Folder /><span>{{ path }}</span>
            <button type="button" :aria-label="$t('Remove {0}', [path])" :disabled="isBusy || isReading" @click="emit('scan', paths.filter((_, i) => i !== index))"><X /></button>
          </li>
        </ul>
        <Button variant="outline" :disabled="isBusy || isReading" @click="browse('')"><Plus />{{ $t('Add folder') }}</Button>
        <p>{{ $t('The addons folder is always scanned.') }}
          <button class="link" :title="config.addonPath" :disabled="isBusy || isReading" @click="browse(null)">{{ $t('Open addons folder') }}</button>
        </p>
        <p v-if="isBusy" role="status">{{ $t('SAVING...') }}</p>
      </template>
      <template v-else>
        <div class="actions">
          <Input v-model="address" :placeholder="$t('Folder path')" :aria-label="$t('Folder path')" :disabled="isReading" @keyup.enter="browse(address)" />
          <Button variant="outline" :disabled="isReading" @click="browse(address)">{{ $t('GO') }}</Button>
        </div>
        <button class="link" :disabled="isReading || directory.parent === directory.path" @click="browse(directory.parent)">{{ $t('↑ PARENT FOLDER') }}</button>
        <ul class="browser">
          <li v-for="path in directory.directories" :key="path">
            <button :disabled="isReading" @click="browse(path)"><Folder />{{ path.split(/[\\/]/).pop() || path }}</button>
          </li>
        </ul>
      </template>
      <p v-if="isUnavailable" role="alert">{{ $t('Could not open or scan the folder. Check the path and permissions.') }}</p>
      <p v-else-if="isFailed" role="alert">{{ $t('Could not load or save addons. Close game clients and check the source folders and cache permissions.') }}</p>
      <div class="actions">
        <Button variant="outline" :disabled="isBusy || isReading" @click="directory ? (directory = null, isUnavailable = false) : emit('close')">{{ $t(directory ? 'Cancel' : 'Close') }}</Button>
        <Button v-if="directory" :disabled="isReading || !address.trim()" @click="addFolder"><FolderOpen />{{ $t('Use folder') }}</Button>
      </div>
    </div>
  </LauncherDialog>
</template>

<style scoped>
.paths { display:flex; flex-direction:column; gap:14px; font-size:13px; }
p, small { color:var(--muted-foreground); }
ul { max-height:32vh; overflow:auto; border:1px solid var(--border); border-radius:6px; }
li, .actions, li button { display:flex; gap:10px; align-items:center; }
li { padding:8px 12px; overflow-wrap:anywhere; }
li + li { border-top:1px solid var(--border); }
li span { flex:1; }
li svg { width:16px; height:16px; flex-shrink:0; }
button { cursor:pointer; }
.link { color:var(--primary); text-decoration:underline; text-align:left; }
.actions { justify-content:flex-end; }
.browser { min-height:140px; }
.browser button { width:100%; text-align:left; }
.browser li:hover { background:var(--muted); }
[role="alert"] { color:#ff9b8c; }
</style>
