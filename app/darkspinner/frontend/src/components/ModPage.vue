<script setup>
import { computed, ref, watch } from 'vue'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Card } from '@/components/ui/card'
import { DialogTitle } from '@/components/ui/dialog'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import LauncherDialog from './LauncherDialog.vue'
import ModPortrait from './ModPortrait.vue'
import { GetModConfiguration, SaveModProfile } from '../platform'

const props = defineProps({ profile:{ type:Object, required:true } })
const emit = defineEmits(['close'])
const configuration = ref({ sporePath:'', creatures:[], heroes:[], sourceError:'' })
const bindings = ref([])
const selectedCreation = ref('')
const selectedHero = ref('1667741389')
const selectedCategory = ref('Hero')
const characterSearch = ref('')
const search = ref('')
const isBusy = ref(false)
const isConfigurationValid = ref(false)
const error = ref('')
const visibleCreatures = computed(() => configuration.value.creatures.filter(creature => creature.name.toLowerCase().includes(search.value.toLowerCase())).slice(0, 60))
const creation = computed(() => configuration.value.creatures.find(candidate => candidate.id === selectedCreation.value))
const hero = computed(() => configuration.value.heroes.find(candidate => String(candidate.noun) === selectedHero.value))
const categories = computed(() => ['Hero','Minion','Lieutenant','Captain','Elite','Boss','Agent','Support','Pet','Neutral','Destructible','Other'].filter(category => ['Hero','Minion','Captain','Elite'].includes(category) || configuration.value.heroes.some(character => character.category === category)))
const visibleCharacters = computed(() => configuration.value.heroes.filter(character => character.category === selectedCategory.value && `${character.name} ${character.nounName}`.toLowerCase().includes(characterSearch.value.toLowerCase())))
watch(selectedCategory, () => {
  characterSearch.value = ''
  selectedHero.value = selectedCategory.value === 'Hero' ? '1667741389' : String(configuration.value.heroes.find(character => character.category === selectedCategory.value && !bindings.value.some(binding => binding.heroNoun === character.noun))?.noun || '')
})


function heroFor(noun) { return configuration.value.heroes.find(candidate => candidate.noun === noun) }
function creatureFor(id) { return configuration.value.creatures.find(candidate => candidate.id === id) }

async function refresh() {
  configuration.value = await GetModConfiguration(props.profile.loginName)
  bindings.value = configuration.value.bindings
  isConfigurationValid.value = true
}

async function perform(operation) {
  if (isBusy.value) return
  isBusy.value = true
  error.value = ''
  try { await operation() } catch (failure) { error.value = String(failure?.message || failure) }
  finally { isBusy.value = false }
}

function bind() {
  if (!creation.value || !hero.value) return
  if (bindings.value.some(binding => binding.heroNoun === hero.value.noun)) return
  bindings.value.push({ heroNoun:hero.value.noun, creationId:creation.value.id })
}

async function save(isResyncRequested) {
  if (!isConfigurationValid.value) return
  await perform(async () => {
    await SaveModProfile({ loginName:props.profile.loginName, isResyncRequested, bindings:bindings.value })
    emit('close')
  })
}

void perform(refresh)
</script>
<template>
    <LauncherDialog :is-dismissible="!isBusy" :width="980" @close="emit('close')">
      <div class="notice-card onboarding-card profile-creation-notice mod-editor">
        <DialogTitle as="h2">{{ $t('Spore bindings for {0}', [profile.displayName || profile.loginName]) }}</DialogTitle>
          <p v-if="isConfigurationValid && (!configuration.sporePath || configuration.sourceError)" class="mod-error">{{ $t(configuration.sourceError || 'Set your Spore folder in Config to choose creatures.') }}</p>
          <div v-if="isConfigurationValid" class="mod-grid">
            <Card class="mod-panel">
              <h3>{{ $t("CREATURE → CHARACTER") }}</h3>
              <Input v-model="search" :placeholder='$t("SEARCH CREATURES")' :aria-label='$t("Search creatures")' :disabled="isBusy" />
              <div class="mod-selectors">
              <div class="mod-selector"><label>{{ $t("CREATURE") }}</label>
              <Select v-model="selectedCreation" :disabled="isBusy || !configuration.creatures.length"><SelectTrigger :aria-label='$t("Creature")'><span v-if="creation" class="mod-option"><ModPortrait :creation-id="creation.id" :label="creation.name" />{{ creation.name }}</span><SelectValue v-else :placeholder='$t("SELECT A CREATURE")' /></SelectTrigger><SelectContent class="mod-selection"><SelectItem v-for="candidate in visibleCreatures" :key="candidate.id" :value="candidate.id"><span class="mod-option"><ModPortrait :creation-id="candidate.id" :label="candidate.name" /><span>{{ candidate.name }}<small v-if="candidate.isPersonal">{{ $t("YOUR CREATIONS") }}</small></span></span></SelectItem><p v-if="visibleCreatures.length === 60" class="mod-copy">{{ $t("Search to narrow the list.") }}</p></SelectContent></Select>
              </div>
              <div class="mod-selector"><label>{{ $t("CHARACTER") }}</label>
              <Select v-model="selectedCategory" :disabled="isBusy"><SelectTrigger :aria-label='$t("Character category")' :title='$t("Bindings apply to the selected noun, including promoted variants that share it")'><SelectValue :placeholder='$t("SELECT CATEGORY")' /></SelectTrigger><SelectContent><SelectItem v-for="category in categories" :key="category" :value="category">{{ $t(category) }}</SelectItem></SelectContent></Select>
              <Input v-model="characterSearch" :placeholder='$t("SEARCH CHARACTERS")' :aria-label='$t("Search characters")' :disabled="isBusy" />
              <Select v-model="selectedHero" :disabled="!selectedCreation || isBusy"><SelectTrigger :aria-label='$t("Character")'><span v-if="hero" class="mod-option"><img v-if="hero.portraitUrl" :src="hero.portraitUrl" alt="">{{ hero.name }}</span><SelectValue v-else :placeholder='$t("SELECT A CHARACTER")' /></SelectTrigger><SelectContent class="mod-selection"><SelectItem v-for="candidate in visibleCharacters" :key="candidate.noun" :value="String(candidate.noun)" :disabled="bindings.some(binding => binding.heroNoun === candidate.noun)"><span class="mod-option"><img v-if="candidate.portraitUrl" :src="candidate.portraitUrl" alt=""><span>{{ candidate.name }}<small v-if="candidate.nounName">{{ candidate.nounName }}</small></span></span></SelectItem></SelectContent></Select>
              </div>
              </div>
              <Button :disabled="!creation || !hero || isBusy || bindings.some(binding => binding.heroNoun === hero?.noun)" @click="bind">{{ $t("ADD BINDING") }}</Button>
            </Card>

            <Card class="mod-panel">
              <h3>{{ $t("PROFILE BINDINGS ") }}<small>{{ $t(bindings.length) }}</small></h3>
              <p v-if="!bindings.length" class="mod-copy">{{ $t("Select a creature, category and character.") }}</p>
              <div v-for="binding in bindings" :key="binding.heroNoun" class="mod-binding">
                <ModPortrait :creation-id="binding.creationId" :label="creatureFor(binding.creationId)?.name" />
                <span class="mod-binding-name">{{ creatureFor(binding.creationId)?.name || $t('Imported creature') }}<small>→ {{ heroFor(binding.heroNoun)?.name || binding.heroNoun }} &middot; {{ $t(heroFor(binding.heroNoun)?.category) }}</small></span>
                <img v-if="heroFor(binding.heroNoun)?.portraitUrl" class="mod-hero-portrait" :src="heroFor(binding.heroNoun).portraitUrl" alt="">
                <div class="mod-binding-actions"><button type="button" :disabled="isBusy" @click="bindings = bindings.filter(candidate => candidate !== binding)">{{ $t("DELETE") }}</button></div>
              </div>
            </Card>
          </div>
        <p v-if="error" class="mod-error" role="alert">{{ $t(error) }}</p>
        <p v-if="isBusy && !isConfigurationValid" class="mod-copy">{{ $t("Loading Spore creatures…") }}</p>
        <p v-if="isConfigurationValid" class="mod-copy">{{ $t("Resync saves these bindings and restores non-imported creatures to their installed appearance. Imported creatures, inventory and Crogenitor progress are kept.") }}</p>
        <div class="onboarding-actions">
          <Button variant="outline" :disabled="isBusy" @click="emit('close')">{{ $t("CANCEL") }}</Button>
          <Button variant="outline" :disabled="isBusy || !isConfigurationValid" :title='$t("Save these bindings and refresh non-imported creatures from their installed templates. Keep previous appearance references, imported bindings, inventory and progression.")' @click="save(true)">{{ $t("RESYNC") }}</Button>
          <Button :disabled="isBusy || !isConfigurationValid" @click="save(false)">{{ $t(isBusy && isConfigurationValid ? 'SAVING...' : 'SAVE CROGENITOR') }}</Button>
        </div>
      </div>
    </LauncherDialog>
</template>

<style scoped>
.mod-copy, .mod-panel small { color:var(--muted-foreground); font-size:12px; line-height:1.5; }
.mod-grid { display:grid; grid-template-columns:minmax(0, 1.3fr) minmax(0, 1fr); gap:16px; }
.mod-selectors { display:grid; grid-template-columns:repeat(2, minmax(0, 1fr)); gap:12px; }
.mod-selector { display:flex; flex-direction:column; gap:8px; min-width:0; }
.mod-panel { padding:16px; display:flex; flex-direction:column; gap:12px; min-width:0; }
.mod-panel h3 { font-size:12px; letter-spacing:.12em; margin:0; }
.mod-panel label { display:flex; gap:10px; flex-wrap:wrap; font-size:11px; letter-spacing:.08em; align-items:center; }
.mod-option { display:flex; gap:12px; align-items:center; min-height:44px; }
.mod-panel :deep([data-slot="select-trigger"]) { width:100%; height:40px; min-width:0; overflow:hidden; }
.mod-selector .mod-option { min-height:28px; gap:8px; font-size:12px; overflow:hidden; white-space:nowrap; }
.mod-selector .mod-option img, .mod-selector :deep(.mod-portrait) { width:28px; height:28px; flex-shrink:0; }
.mod-option img, .mod-hero-portrait { width:44px; height:44px; object-fit:contain; }
.mod-panel small { display:block; letter-spacing:normal; }
.mod-binding { display:flex; gap:10px; align-items:center; padding:10px 0; border-bottom:1px solid var(--border); }
.mod-binding-name { flex:1; min-width:0; overflow-wrap:anywhere; font-size:13px; }
.mod-binding-actions { display:flex; flex-direction:column; gap:8px; }
.mod-binding-actions button { color:var(--primary); font-size:11px; text-align:left; cursor:pointer; }
.mod-error { color:#ff9b8c; font-size:13px; overflow-wrap:anywhere; }
.mod-actions { display:flex; align-items:center; gap:12px; justify-content:flex-end; }
.mod-selection { max-height:360px; }
.mod-empty { display:flex; flex-direction:column; gap:16px; text-align:center; align-items:center; color:var(--muted-foreground); font-size:13px; }
.mod-empty h2 { color:var(--foreground); }
.mod-source-status { display:flex; align-items:center; gap:12px; margin-bottom:16px; }
@media (max-width:800px) { .mod-grid { grid-template-columns:1fr; } }
</style>
