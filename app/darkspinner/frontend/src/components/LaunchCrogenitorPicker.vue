<script setup>
import { computed, ref } from 'vue'
import { Button } from '@/components/ui/button'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import CrogenitorActions from './CrogenitorActions.vue'
import SporeBindings from './ModPage.vue'
import { profileLastPlayedDate } from '../profile'

const props = defineProps({ profiles:Array, selectedKey:String, isDisabled:Boolean, isCreationDisabled:Boolean, isActionDisabled:Boolean, isShiftHeld:Boolean, isSporeEnabled:Boolean })
const selectedEntry = computed(() => props.profiles.find(entry => entry.key === props.selectedKey))
const selectedProfile = computed(() => selectedEntry.value?.profile)
const canBind = computed(() => props.isSporeEnabled && selectedEntry.value?.kind === 'play')
const bindingProfile = ref(null)
const emit = defineEmits(['select', 'create', 'control-panel', 'reset-display', 'delete'])
const newMenu = ref(null)
function create(kind) {
  newMenu.value.open = false
  emit('create', kind)
}
</script>

<template>
  <div class="pilot-select-row">
    <details ref="newMenu" class="crogenitor-new" :inert="isDisabled || isCreationDisabled">
      <Button as="summary" variant="outline" class="identity-create">{{ $t("+ NEW") }}</Button>
      <div class="crogenitor-actions-list">
        <button type="button" @click="create('play')">{{ $t("LOCAL CROGENITOR") }}</button>
        <button type="button" @click="create('remote')">{{ $t("REMOTE CROGENITOR") }}</button>
      </div>
    </details>
    <Select :model-value="selectedKey || undefined" :disabled="isDisabled" @update:model-value="emit('select', $event)">
      <SelectTrigger class="profile-select-trigger" :aria-label='$t("Crogenitor")'><SelectValue :placeholder='$t("SELECT CROGENITOR")'>{{ selectedProfile?.displayName || selectedProfile?.loginName || $t('SELECT CROGENITOR') }}</SelectValue></SelectTrigger>
      <SelectContent>
        <SelectItem v-for="entry in profiles" :key="entry.key" :value="entry.key" class="launch-profile-option" :data-profile-kind="entry.kind" :aria-label="`${entry.profile.displayName || entry.profile.loginName}, ${$t(entry.kind === 'remote' ? 'Remote' : 'Local')}`">
          <span class="profile-option profile-detail-option">
            <span class="profile-option-photo"><img v-if="entry.profile.avatarUrl" :src="entry.profile.avatarUrl" alt=""></span>
            <span class="profile-option-copy"><strong>{{ entry.profile.displayName || entry.profile.loginName }}</strong><small v-if="entry.kind === 'remote'">{{ entry.profile.serverAddress }}</small><small v-if="entry.profile.isTutorialCompletionPending">{{ $t("Starter loadout queued") }}</small></span>
            <span class="profile-option-level">{{ $t("LEVEL ") }}{{ $t(entry.profile.crogenitorLevel) }}</span>
            <small class="profile-option-last-played">{{ $t("LAST PLAYED ") }}{{ $t(profileLastPlayedDate(entry.profile)) }}</small>
          </span>
        </SelectItem>
      </SelectContent>
    </Select>
    <CrogenitorActions :is-shift-held="isShiftHeld" :disabled="isDisabled || !selectedKey" :is-mutation-disabled="isActionDisabled" :is-control-panel-available="true" :is-spore-enabled="canBind" :is-deletable="false" @control-panel="emit('control-panel')" @bind-spore="bindingProfile = selectedProfile" @reset-display="emit('reset-display')" @delete="emit('delete', $event)" />
    <SporeBindings v-if="bindingProfile" :profile="bindingProfile" @close="bindingProfile = null" />
  </div>
</template>

<style scoped>
.launch-profile-option .profile-option-photo { border:1px solid var(--crogenitor-local-accent); }
.launch-profile-option[data-profile-kind="remote"] .profile-option-photo { border-color:var(--crogenitor-remote-accent); }
.launch-profile-option .profile-option-photo img { width:100%; height:100%; }
</style>
