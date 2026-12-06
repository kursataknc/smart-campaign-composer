<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, ref, useId, watch } from 'vue'
import { messageFor } from '../api/errors'
import { analyzeTemplate, checkEstimate, FIRST_NAME_FALLBACK_RUNES, nameRunes } from '../lib/template'
import { LIMITS } from '../lib/runes'
import { useAnnounceStore } from '../stores/announce'
import { useCampaignStore } from '../stores/campaign'
import ApproveBar from './ApproveBar.vue'
import Counter from './Counter.vue'
import RepeatNotice from './RepeatNotice.vue'
import SmsSegments from './SmsSegments.vue'
import TemplatePreview from './TemplatePreview.vue'

const store = useCampaignStore()
const announce = useAnnounceStore()
const uid = useId()
const firstNameTag = '{{first_name}}'

const state = computed(() => store.state)
const phase = computed(() => state.value.phase)
const content = computed(() => ('content' in state.value ? state.value.content : null))
const streamError = computed(() => (state.value.phase === 'audience' ? state.value.error : undefined))
const editError = computed(() => (state.value.phase === 'review' ? state.value.error : undefined))
const draft = computed(() => (state.value.phase === 'streaming' ? state.value.draft : null))
const retrying = computed(() => state.value.phase === 'streaming' && state.value.retrying)
const repaired = computed(() => state.value.phase === 'review' && state.value.repaired === true)
const editing = computed(() => ['review', 'saving', 'approving', 'stale'].includes(phase.value))
const locked = computed(() => phase.value !== 'review')
const approval = computed(() => (state.value.phase === 'approved' ? state.value.campaign.approval : null))
const approvedContent = computed(() => (state.value.phase === 'approved' ? state.value.campaign.content : null))

// The editor holds what the user typed; it resets whenever a different stored
// revision arrives (a save, a reload).
const sms = ref('')
const subject = ref('')
const body = ref('')
watch(
  () => content.value?.revision,
  () => {
    sms.value = content.value?.sms_body ?? ''
    subject.value = content.value?.email_subject ?? ''
    body.value = content.value?.email_body ?? ''
  },
  { immediate: true },
)
const dirty = computed(() => !!content.value && (sms.value !== content.value.sms_body || subject.value !== content.value.email_subject || body.value !== content.value.email_body))
// The counters use the revision's name budget. Save and aria-invalid use only
// the fallback length, so the browser is never stricter than the server.
const names = computed(() => nameRunes(content.value?.max_first_name_runes))
const tooLong = (text: string, limit: number) => !checkEstimate(text, limit, FIRST_NAME_FALLBACK_RUNES).ok
const overLimit = computed(() => tooLong(sms.value, LIMITS.sms) || tooLong(subject.value, LIMITS.subject) || tooLong(body.value, LIMITS.emailBody))

function varWarnings(text: string): string[] {
  const r = analyzeTemplate(text)
  const out = r.unknown.map((n) => `Unknown variable {{${n}}}: only {{first_name}} is supported.`)
  if (r.malformed.length > 0) out.push('There is an unclosed, empty or stray {{ }} marker.')
  return out
}
const smsWarn = computed(() => varWarnings(sms.value))
const subjectWarn = computed(() => varWarnings(subject.value))
const bodyWarn = computed(() => varWarnings(body.value))

const alertBox = ref<HTMLElement | null>(null)
const draftBox = ref<HTMLElement | null>(null)
const smsEl = ref<HTMLTextAreaElement | null>(null)
const generateBtn = ref<HTMLButtonElement | null>(null)
const staleBox = ref<HTMLElement | null>(null)
watch(streamError, async (e) => {
  if (e) {
    await nextTick()
    alertBox.value?.focus()
  }
})
watch(phase, async (p, before) => {
  if (p === 'stale') {
    await nextTick()
    staleBox.value?.focus()
  }
  if (p === 'streaming') {
    announce.say('Generating the content.')
    await nextTick()
    draftBox.value?.focus()
  }
  if (p === 'review' && (before === 'streaming' || before === 'stale')) {
    await nextTick()
    smsEl.value?.focus()
  }
  if (p === 'audience' && before === 'streaming' && !streamError.value) {
    await nextTick()
    generateBtn.value?.focus() // the stream was cancelled: back to where it started
  }
  if (p === 'review' && before === 'streaming') announce.say('The content is ready for review.')
  if (p === 'approved' && before === 'approving') announce.say('The campaign was approved.')
})

onBeforeUnmount(() => store.abortGenerate())

function save() {
  if (!dirty.value || overLimit.value) return
  void store.save({ sms_body: sms.value, email_subject: subject.value, email_body: body.value })
}
</script>

<template>
  <div class="narrow">
    <!-- Nothing generated yet, or the last attempt failed -->
    <template v-if="phase === 'audience'">
      <div v-if="streamError" ref="alertBox" class="notice error" role="alert" tabindex="-1">{{ messageFor(streamError) }}</div>
      <p v-else class="muted">The AI writes an SMS and an email for this audience. Nothing is sent until you approve.</p>
      <div class="row">
        <button ref="generateBtn" class="primary" type="button" data-test="generate" @click="store.generate()">{{ streamError ? 'Try again' : 'Generate content' }}</button>
      </div>
    </template>

    <!-- Streaming: previews only -->
    <template v-else-if="phase === 'streaming'">
      <div ref="draftBox" data-test="draft" aria-busy="true" tabindex="-1" aria-label="Content preview">
        <p v-if="retrying" class="notice warn" data-test="retrying" role="status">The AI is correcting its answer…</p>
        <p class="muted">Preview (not final yet)</p>
        <h3>SMS</h3>
        <p data-test="draft-sms" class="preview"><TemplatePreview :text="draft?.sms_body ?? ''" /></p>
        <h3>Email subject</h3>
        <p data-test="draft-subject" class="preview"><TemplatePreview :text="draft?.email_subject ?? ''" /></p>
        <h3>Email body</h3>
        <p data-test="draft-body" class="preview"><TemplatePreview :text="draft?.email_body ?? ''" /></p>
      </div>
      <div class="row">
        <button type="button" data-test="cancel-generate" @click="store.abortGenerate()">Cancel</button>
      </div>
      <ApproveBar :state="state" :dirty="false" />
    </template>

    <!-- Review / edit -->
    <template v-else-if="editing">
      <p v-if="repaired" class="muted">The AI corrected its first answer once before this result.</p>
      <p class="muted" data-test="revision">Revision {{ content?.revision }} ({{ content?.source === 'human_edit' ? 'edited by you' : 'written by the AI' }})</p>
      <div v-if="phase === 'stale'" ref="staleBox" class="notice warn" data-test="stale" tabindex="-1">
        <strong data-mark="Notice:">The content changed elsewhere.</strong> Reload to review the current version before approving.
        <div class="row"><button type="button" data-test="reload" @click="store.reload()">Reload</button></div>
      </div>
      <form novalidate @submit.prevent="save">
        <label :for="`${uid}-sms`">SMS</label>
        <textarea :id="`${uid}-sms`" ref="smsEl" v-model="sms" data-test="sms" :disabled="locked" :aria-describedby="`${uid}-sms-count ${sms ? `${uid}-sms-segments ` : ''}${uid}-sms-vars`" :aria-invalid="tooLong(sms, LIMITS.sms)" />
        <p class="muted"><Counter :id="`${uid}-sms-count`" data-test="sms-count" :text="sms" :limit="LIMITS.sms" :names="names" /></p>
        <SmsSegments v-if="sms" :id="`${uid}-sms-segments`" :text="sms" :names="names" />
        <p :id="`${uid}-sms-vars`" data-test="sms-vars" :class="{ 'notice warn': smsWarn.length }">{{ smsWarn.join(' ') }}</p>

        <label :for="`${uid}-subject`">Email subject</label>
        <input :id="`${uid}-subject`" v-model="subject" type="text" data-test="subject" :disabled="locked" :aria-describedby="`${uid}-subject-count ${uid}-subject-vars`" :aria-invalid="tooLong(subject, LIMITS.subject)" />
        <p class="muted"><Counter :id="`${uid}-subject-count`" data-test="subject-count" :text="subject" :limit="LIMITS.subject" :names="names" /></p>
        <p :id="`${uid}-subject-vars`" data-test="subject-vars" :class="{ 'notice warn': subjectWarn.length }">{{ subjectWarn.join(' ') }}</p>

        <label :for="`${uid}-body`">Email body</label>
        <textarea :id="`${uid}-body`" v-model="body" data-test="body" :disabled="locked" :aria-describedby="`${uid}-body-count ${uid}-body-vars`" :aria-invalid="tooLong(body, LIMITS.emailBody)" />
        <p class="muted"><Counter :id="`${uid}-body-count`" data-test="body-count" :text="body" :limit="LIMITS.emailBody" :names="names" /></p>
        <p :id="`${uid}-body-vars`" data-test="body-vars" :class="{ 'notice warn': bodyWarn.length }">{{ bodyWarn.join(' ') }}</p>

        <p class="muted">Limits count characters (Unicode code points). <code>{{ firstNameTag }}</code> is counted as {{ names }} characters: the longest first name in your audience when this version was saved (at least 10). The server has the last word: it checks a change against today's audience, and skips anyone whose name no longer fits at approval. The SMS segment figure is an estimate for information only (it affects cost, not the limit): operators can count differently, and national language tables are not counted.</p>
        <div v-if="editError" class="notice error" role="alert" data-test="edit-error">{{ messageFor(editError) }}</div>
        <div class="row">
          <button type="submit" data-test="save" :disabled="locked || !dirty || overLimit">{{ phase === 'saving' ? 'Saving…' : 'Save changes' }}</button>
        </div>
      </form>
      <RepeatNotice v-if="phase === 'review' && !dirty && content && store.campaign" :id="store.campaign.id" :revision="content.revision" />
      <ApproveBar :state="state" :dirty="dirty" @approve="(o) => store.approve(o)" />
    </template>

    <!-- Approved: the content is read only -->
    <template v-else-if="phase === 'approved'">
      <div class="notice ok" data-test="approved"><strong data-mark="Done:">Campaign approved.</strong> The messages were queued for the mock provider.</div>
      <dl v-if="approval" class="stats">
        <div>
          <dt data-test="queued-label">Recipients queued</dt>
          <dd data-test="queued">{{ approval.queued.total }}</dd>
        </div>
      </dl>
      <p v-if="approval" class="muted" data-test="queued-channels">{{ approval.queued.sms }} by SMS, {{ approval.queued.email }} by email (a person reachable on both gets both messages).</p>
      <template v-if="approvedContent">
        <h3>SMS</h3>
        <p class="preview"><TemplatePreview :text="approvedContent.sms_body" /></p>
        <h3>Email subject</h3>
        <p class="preview"><TemplatePreview :text="approvedContent.email_subject" /></p>
        <h3>Email body</h3>
        <p class="preview"><TemplatePreview :text="approvedContent.email_body" /></p>
      </template>
    </template>
  </div>
</template>
