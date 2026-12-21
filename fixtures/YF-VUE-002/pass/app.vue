<template>
  <ul><li v-for="x in xs" :key="x.id">{{ x.name }}</li></ul>
</template>
<script setup>
const c = computed(() => other.value + 1);
</script>
