<script setup lang="ts">
// Blocks the app until the user accepts the current terms of use, when the
// server has terms turned on ([terms] version + file). Super admins are never
// asked. The server records who accepted, which version, when and from where.
import { ref, onMounted } from 'vue'
import { useRouter } from 'vue-router'
import { api } from '@/services/api'
import { useAuthStore } from '@/stores/auth'
import { Button } from '@/components/ui/button'

const authStore = useAuthStore()
const router = useRouter()
const required = ref(false)
const version = ref('')
const text = ref('')
const agreed = ref(false)
const saving = ref(false)
const error = ref('')

async function load() {
  try {
    const res = await api.get('/terms')
    const d = res.data.data || {}
    required.value = !!d.required
    version.value = d.version || ''
    text.value = d.text || ''
  } catch {
    required.value = false // never lock people out because the check failed
  }
}

async function accept() {
  saving.value = true
  error.value = ''
  try {
    await api.post('/terms/accept', { version: version.value })
    required.value = false
  } catch (e: any) {
    error.value = e?.response?.data?.message || 'Could not save, please try again.'
    if (e?.response?.status === 409) await load()
  } finally {
    saving.value = false
  }
}

async function logout() {
  await authStore.logout()
  router.push('/login')
}

onMounted(() => {
  if (authStore.isAuthenticated) load()
})
</script>

<template>
  <div
    v-if="required"
    class="fixed inset-0 z-[100] flex items-center justify-center bg-black/80 p-4"
    role="dialog"
    aria-modal="true"
    aria-labelledby="terms-title"
  >
    <div class="flex max-h-[90vh] w-full max-w-2xl flex-col rounded-xl border border-white/10 bg-[#111113] text-white shadow-2xl light:border-gray-200 light:bg-white light:text-gray-900">
      <div class="border-b border-white/10 px-6 py-4 light:border-gray-200">
        <h2 id="terms-title" class="text-lg font-semibold">Terms of use</h2>
        <p class="text-sm text-white/60 light:text-gray-500">Please read and accept these terms to continue.</p>
      </div>
      <div class="flex-1 overflow-y-auto whitespace-pre-wrap px-6 py-4 text-sm leading-relaxed text-white/80 light:text-gray-700">{{ text }}</div>
      <div class="space-y-3 border-t border-white/10 px-6 py-4 light:border-gray-200">
        <label class="flex cursor-pointer items-start gap-2 text-sm">
          <input v-model="agreed" type="checkbox" class="mt-0.5 h-4 w-4 accent-emerald-500" />
          <span>I have read and agree to these terms on behalf of my business.</span>
        </label>
        <p v-if="error" class="text-sm text-red-400">{{ error }}</p>
        <div class="flex items-center justify-between gap-3">
          <button type="button" class="text-sm text-white/50 hover:underline light:text-gray-500" @click="logout">Log out</button>
          <Button :disabled="!agreed || saving" @click="accept">{{ saving ? 'Saving…' : 'Accept and continue' }}</Button>
        </div>
      </div>
    </div>
  </div>
</template>
