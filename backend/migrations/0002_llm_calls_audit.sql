-- Phase 4: record why a call ended and whether the prompt cache worked.
ALTER TABLE llm_calls
    ADD COLUMN stop_reason            text,
    ADD COLUMN cache_read_tokens      int,
    ADD COLUMN cache_creation_tokens  int;
