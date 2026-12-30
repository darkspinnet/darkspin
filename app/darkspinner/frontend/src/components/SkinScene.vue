<script setup>
defineProps({ portraits: Array })
const featuredMember = defineModel()
</script>

<template>
  <div class="skin-scene" :aria-hidden="!portraits.length">
    <img v-if="portraits.length" class="showcase-hero" :src="portraits[featuredMember]" alt="">
    <div v-if="portraits.length > 1" class="showcase-members">
      <button v-for="(portrait, index) in portraits" :key="index" type="button"
        :aria-label="$t('Show squad member {0}', [index + 1])" :aria-pressed="featuredMember === index"
        @click="featuredMember = index">
        <img :src="portrait" alt="">
      </button>
    </div>
  </div>
</template>
