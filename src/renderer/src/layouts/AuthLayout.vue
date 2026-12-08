<template>
  <v-app>
    <v-main class="auth-main">
      <login-backdrop />
      <router-view />
    </v-main>
  </v-app>
</template>

<script lang="ts">
import LoginBackdrop from '@/components/auth/LoginBackdrop.vue'

export default {
  name: 'AuthLayout',
  components: { LoginBackdrop },
}
</script>

<style scoped>
/* The sign-in card sits in the middle of the window, whatever its own
 * height happens to be. */
.auth-main {
  display: flex;
  align-items: center;
  justify-content: center;
  height: 100%;
  position: relative;
  overflow: hidden;
}
</style>
