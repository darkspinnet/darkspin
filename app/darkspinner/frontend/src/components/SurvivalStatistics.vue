<script setup>
import { computed, ref } from 'vue'
import ConfigHelp from './ConfigHelp.vue'

const props = defineProps({ activity:{ type:Object, required:true }, isPersonal:Boolean })
const arenas = { cryos_1:'Cryos', nocturna_1:'Nocturna', test_survivor_arena:'Survivor Arena' }
const modes = { survival:'SURVIVAL', campaign:'CAMPAIGN', replay:'REPLAY' }
const counters = ['run_count', 'round_count', 'completed_count', 'elapsed_second', 'kill_count', 'boss_count', 'equipment_count', 'dna_earned']
const formatter = new Intl.NumberFormat(undefined, { maximumFractionDigits:2 })
const bracket = ref('solo')
const leaders = computed(() => (props.activity.survival_leaders || []).filter(row => (row.party_size > 1) === (bracket.value === 'party')))
const rarities = { basic:'Basic', uncommon:'Uncommon', rare:'Rare', epic:'Epic', unique:'Unique', rare_unique:'Rare Unique', epic_unique:'Epic Unique' }
const roundRows = computed(() => (props.activity.round_totals || []).filter(row => row.mode === 'survival'))
const hasDetails = computed(() => Array.isArray(props.activity.round_totals))
const performance = computed(() => {
  const totals = { peak:0, fastest_ms:0, defeats:Array(11).fill(0), clear_ms:0, cleared:0, boss_ms:0, boss_count:0 }
  const byRound = new Map()
  const brackets = [{ label:'Solo', started:0, completed:0 }, { label:'Co-op', started:0, completed:0 }]
  for (const row of roundRows.value) {
    for (const key of ['started','completed','cleared','clear_ms','boss_ms','boss_count','deaths','revives','health','energy','obelisks','drops','xp','catalysts',...Object.keys(rarities)]) {
      totals[key] = (totals[key] || 0) + row[key]
    }
    totals.peak = Math.max(totals.peak, row.peak)
    if (row.fastest_ms && (!totals.fastest_ms || row.fastest_ms < totals.fastest_ms)) totals.fastest_ms = row.fastest_ms
    if (row.defeat_wave) totals.defeats[row.defeat_wave - 1] += row.started
    const group = brackets[Number(row.party_size > 1)]
    group.started += row.started
    group.completed += row.completed
    const entry = byRound.get(row.round) || { round:row.round, cashOuts:0, rewards:0, started:0, completed:0 }
    entry.started += row.started
    entry.completed += row.completed
    entry.cashOuts += row.cash_outs
    entry.rewards += row.rewards
    byRound.set(row.round, entry)
  }
  return { ...totals, brackets, rounds:[...byRound.values()].sort((a,b) => a.round - b.round) }
})
function seconds(ms, count = 1) {
  return count && ms ? formatter.format(ms / count / 1000) : '—'
}
function percentage(row) {
  return row.started ? (row.completed / row.started).toLocaleString(undefined, { style:'percent', maximumFractionDigits:1 }) : '—'
}
function summarize(mode, isLifetime = false) {
  const total = { mode, highest_round:0 }
  for (const key of counters) total[key] = 0
  const maps = new Map()
  for (const row of props.activity.round_totals || []) {
    if (row.mode !== mode || isLifetime) continue
    for (const key of ['xp','catalysts']) total[key] = (total[key] || 0) + row[key]
  }
  for (const row of props.activity.mode_totals || []) {
    if (row.mode !== mode || row.is_lifetime !== isLifetime) continue
    for (const key of counters) total[key] += row[key]
    total.highest_round = Math.max(total.highest_round, row.highest_round)
    if (arenas[row.map]) maps.set(row.map, (maps.get(row.map) || 0) + row.round_count)
  }
  const highest = Math.max(0, ...maps.values())
  total.favorites = [...maps].filter(([, count]) => count === highest).map(([map]) => arenas[map])
  const seconds = Math.round(total.elapsed_second / Math.max(1, total.round_count))
  total.average = seconds ? Math.floor(seconds / 60) + ':' + String(seconds % 60).padStart(2, '0') : '—'
  return total
}
const comparisons = computed(() => Object.keys(modes).map(mode => summarize(mode)))
const survival = computed(() => comparisons.value[0])
const lifetime = computed(() => summarize('survival', true))
const groups = computed(() => props.isPersonal ? [survival.value, lifetime.value] : [survival.value])
function rate(row, key) {
  return row.elapsed_second && Number.isFinite(row[key]) ? formatter.format(row[key] * 60 / row.elapsed_second) : '—'
}
</script>

<template>
  <figure class="survival-stats">
    <figcaption>{{ $t('SURVIVAL') }}<ConfigHelp text="SURVIVAL">{{ $t('Each Crogenitor counts once per round. Round one starts a run. A successful beam-out completes a round. Time includes the boss fight. Statistics refresh hourly.') }}</ConfigHelp></figcaption>
    <p v-if="!Array.isArray(activity.mode_totals)">{{ $t('Survival statistics are unavailable from this server.') }}</p>
    <template v-else>
      <div class="breakdown">
        <section v-for="(group, index) in groups" :key="index">
          <h4 v-if="isPersonal">{{ $t(index ? 'Lifetime since tracking began' : 'Selected period') }}</h4>
          <p v-if="!group.round_count">{{ $t('No Survival rounds recorded.') }}</p>
          <dl v-else>
            <div><dt>{{ $t('Runs started') }}</dt><dd>{{ formatter.format(group.run_count) }}</dd></div>
            <div><dt>{{ $t('Rounds completed') }}</dt><dd>{{ formatter.format(group.completed_count) }} / {{ formatter.format(group.round_count) }}</dd></div>
            <div><dt>{{ $t('Highest round reached') }}</dt><dd>{{ formatter.format(group.highest_round) }}</dd></div>
            <div><dt>{{ $t('Average round time') }}</dt><dd>{{ group.average }}</dd></div>
            <div><dt>{{ $t('Enemies killed') }}</dt><dd>{{ formatter.format(group.kill_count) }}</dd></div>
            <div><dt>{{ $t('Bosses defeated') }}</dt><dd>{{ formatter.format(group.boss_count) }}</dd></div>
            <div v-if="index && activity.fastest_boss_ms"><dt>{{ $t('Fastest boss kill (s)') }}</dt><dd>{{ seconds(activity.fastest_boss_ms) }}</dd></div>
            <div><dt>{{ $t('Equipment collected') }}</dt><dd>{{ formatter.format(group.equipment_count) }}</dd></div>
            <div><dt>{{ $t('DNA earned') }}</dt><dd>{{ formatter.format(group.dna_earned) }}</dd></div>
            <div class="maps"><dt>{{ $t('Most played map') }}</dt><dd><span v-for="map in group.favorites" :key="map">{{ $t(map) }}</span></dd></div>
          </dl>
        </section>
      </div>
      <template v-if="performance.started">
        <h4>{{ $t('Round performance') }}<ConfigHelp text="SURVIVAL">{{ $t('Wave time starts at spawn and ends when the last enemy dies. Unfinished waves are excluded. Boss time starts when the final boss appears.') }}</ConfigHelp></h4>
        <dl>
          <div><dt>{{ $t('Completion rate') }}</dt><dd>{{ percentage(performance) }}</dd></div>
          <div v-for="group in performance.brackets" :key="group.label"><dt>{{ $t(group.label) }}</dt><dd>{{ percentage(group) }}</dd></div>
          <div><dt>{{ $t('Average wave clear (s)') }}</dt><dd>{{ seconds(performance.clear_ms, performance.cleared) }}</dd></div>
          <div><dt>{{ $t('Average boss kill (s)') }}</dt><dd>{{ seconds(performance.boss_ms, performance.boss_count) }}</dd></div>
          <div><dt>{{ $t('Fastest boss kill (s)') }}</dt><dd>{{ seconds(performance.fastest_ms) }}</dd></div>
          <div v-for="(label,key) in { peak:'Peak enemies alive', deaths:'Deaths', revives:'Heroes revived', obelisks:'Healing obelisks used', health:'Health capsules used', energy:'Energy capsules used', drops:'Equipment dropped', catalysts:'Catalyst drops', xp:'XP awarded' }" :key="key">
            <dt>{{ $t(label) }}</dt><dd>{{ formatter.format(performance[key]) }}</dd>
          </div>
        </dl>
        <h4>{{ $t('Defeats by wave') }}</h4>
        <div class="waves">
          <div v-for="(count,index) in performance.defeats" :key="index">
            <b>{{ count }}</b><i :style="{height: (count * 52 / Math.max(1,...performance.defeats)) + 'px'}"></i>
            <span>{{ index === 10 ? $t('Boss') : index + 1 }}</span>
          </div>
        </div>
        <details>
          <summary>{{ $t('Equipment rarity and Cash Out rewards') }}</summary>
          <h4>{{ $t('Equipment collected') }}</h4>
          <dl><div v-for="(label,key) in rarities" :key="key"><dt>{{ $t(label) }}</dt><dd>{{ formatter.format(performance[key]) }}</dd></div></dl>
          <table>
            <thead><tr><th>{{ $t('Round') }}</th><th>{{ $t('Completion rate') }}</th><th>{{ $t('Cash Outs') }}</th><th>{{ $t('Average parts per Cash Out') }}</th></tr></thead>
            <tbody><tr v-for="row in performance.rounds" :key="row.round"><th>{{ row.round }}</th><td>{{ percentage(row) }}</td><td>{{ row.cashOuts }}</td><td>{{ row.cashOuts ? formatter.format(row.rewards / row.cashOuts) : '—' }}</td></tr></tbody>
          </table>
        </details>
      </template>
      <table>
        <caption>{{ $t('Per minute in the selected period') }}<ConfigHelp text="SURVIVAL">{{ $t('Rates divide credited kills, equipment pickups and DNA pickups by total player minutes. Cash Out rewards are excluded. Rounds are grouped by start time.') }}</ConfigHelp></caption>
        <thead><tr><th>{{ $t('Mode') }}</th><th>{{ $t('Kills') }}</th><th>{{ $t('Equipment') }}</th><th>{{ $t('DNA') }}</th><th v-if="hasDetails">{{ $t('XP') }}</th><th v-if="hasDetails">{{ $t('Catalysts') }}</th></tr></thead>
        <tbody><tr v-for="row in comparisons" :key="row.mode">
          <th scope="row">{{ $t(modes[row.mode]) }}</th>
          <td v-for="key in ['kill_count','equipment_count','dna_earned']" :key="key">{{ rate(row, key) }}</td>
          <td v-if="hasDetails">{{ rate(row, 'xp') }}</td><td v-if="hasDetails">{{ rate(row, 'catalysts') }}</td>
        </tr></tbody>
      </table>
      <section v-if="!isPersonal && Array.isArray(activity.survival_leaders)">
        <h4>{{ $t('Survival leaderboard') }}<ConfigHelp text="SURVIVAL">{{ $t('Each board shows the ten best Crogenitors in the selected period. Highest completed round wins, then fastest boss kill, then fewest deaths.') }}</ConfigHelp></h4>
        <div class="brackets">
          <button v-for="(label,key) in { solo:'Solo', party:'Co-op' }" :key="key" type="button" :aria-pressed="bracket === key" @click="bracket = key">{{ $t(label) }}</button>
        </div>
        <p v-if="!leaders.length">{{ $t('No timed completions recorded.') }}</p>
        <table v-else>
          <thead><tr><th>{{ $t('Crogenitor and squad') }}</th><th>{{ $t('Map') }}</th><th>{{ $t('Challenge') }}</th><th>{{ $t('Round') }}</th><th>{{ $t('Boss (s)') }}</th><th>{{ $t('Deaths') }}</th></tr></thead>
          <tbody><tr v-for="(row,index) in leaders" :key="index">
            <th>{{ index+1 }}. {{ row.player }}<small>{{ row.squad }}</small></th><td>{{ $t(arenas[row.map] || row.map) }}</td>
            <td>{{ row.difficulty }}</td><td>{{ row.round }}</td><td>{{ seconds(row.boss_ms) }}</td><td>{{ row.deaths }}</td>
          </tr></tbody>
        </table>
      </section>
    </template>
  </figure>
</template>

<style scoped>
.survival-stats { grid-column:1/-1; min-width:0; margin:0; padding:16px; border:1px solid var(--border); border-radius:8px; background:var(--background); font-size:12px; font-variant-numeric:tabular-nums; }
figcaption, caption, h4 { text-align:left; margin:0 0 10px; font-weight:600; }
.breakdown { display:grid; grid-template-columns:repeat(auto-fit,minmax(min(100%,340px),1fr)); gap:16px; }
dl { display:grid; grid-template-columns:repeat(auto-fit,minmax(min(100%,135px),1fr)); gap:12px; margin:0; }
dt, p, thead { color:var(--muted-foreground); }
dd { margin:3px 0 0; font-size:16px; font-weight:600; }
.maps { grid-column:1/-1; }
.maps span + span::before { content:' · '; }
table { width:100%; border-collapse:collapse; margin-top:18px; text-align:right; }
td, th { padding:6px 0 6px 6px; border-top:1px solid var(--border); overflow-wrap:anywhere; }
th:first-child { padding-left:0; text-align:left; }
tbody tr:first-child { color:var(--primary); }
h4, details, .brackets + p { margin-top:18px; }
summary, button { cursor:pointer; }
.brackets { display:flex; gap:6px; }
button { padding:6px 16px; border:1px solid var(--border); border-radius:6px; }
button[aria-pressed=true] { color:var(--primary); border-color:currentColor; }
small { display:block; font-weight:400; color:var(--muted-foreground); }
.waves { display:grid; grid-template-columns:repeat(11,1fr); gap:4px; align-items:end; min-height:90px; }
.waves div { text-align:center; }
.waves i { display:block; margin:3px auto; background:var(--primary); width:65%; border-radius:3px 3px 0 0; }
.waves span { color:var(--muted-foreground); }
</style>
