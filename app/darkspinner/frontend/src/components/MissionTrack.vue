<script setup>
import { computed } from 'vue'
import { campaignDetailFor, campaignLabelFor } from '../profile'

const props = defineProps({ level:{ type:Number, required:true } })
const stages = computed(() => {
  if (!props.level) return [0]
  const start = props.level - (props.level - 1) % 4
  return [start, start + 1, start + 2, start + 3]
})
</script>

<template>
  <div class="mission-track">
    <small>{{ $t('HIGHEST CAMPAIGN UNLOCKED') }}</small>
    <div class="mission-stages">
      <span v-for="stage in stages" :key="stage" :aria-current="stage === level ? 'step' : undefined"
        :class="{ cleared: stage < level }">{{ $t(campaignLabelFor(stage)) }}</span>
    </div>
    <strong>{{ $t(campaignDetailFor(level)) }}</strong>
  </div>
</template>
