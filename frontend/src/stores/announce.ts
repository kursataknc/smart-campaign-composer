import { defineStore } from 'pinia'
import { ref } from 'vue'

// One polite live region for the whole app (rendered by App.vue). Components
// say short sentences here instead of each owning a live region.
export const useAnnounceStore = defineStore('announce', () => {
  const message = ref('')
  let n = 0
  function say(text: string): void {
    // A trailing zero-width space on alternate calls makes a repeated sentence
    // a new text node, so a screen reader announces it again.
    message.value = text + (n++ % 2 ? '​' : '')
  }
  return { message, say }
})
