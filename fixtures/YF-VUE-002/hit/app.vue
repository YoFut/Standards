<template>
  <div v-if="a" v-for="x in xs">{{ x }}</div>
</template>
<script setup>
const c = computed(() => { other.value = 1; return other.value; });
</script>
