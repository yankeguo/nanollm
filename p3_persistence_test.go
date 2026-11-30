package main

import (
	"bytes"
	"errors"
	"log"
	"testing"

	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestAsyncCallLoggerIndexInsertFailureIsBestEffort(t *testing.T) {
	db := openCallLoggerTestDB(t)
	store := newFakeCallDetailStore()
	attempts := 0
	require.NoError(t, db.Callback().Create().Before("gorm:create").Register("nanollm_test_insert_failure", func(tx *gorm.DB) {
		attempts++
		tx.AddError(errors.New("simulated index insert outage"))
	}))

	var logs bytes.Buffer
	previousLogWriter := log.Writer()
	log.SetOutput(&logs)
	defer log.SetOutput(previousLogWriter)
	logger := newAsyncGormCallLoggerQueue(db, store, 1)
	logger.Record(CallRecord{Model: "fast", Provider: "primary", RequestJSON: []byte(`{"model":"fast"}`), ResponseJSON: []byte(`{"ok":true}`)})
	logger.Close()

	require.Equal(t, 1, attempts, "a database outage must not create an unbounded retry path")
	require.Contains(t, logs.String(), "llm_call_index insert")
	var count int64
	require.NoError(t, db.Model(&LLMCallIndex{}).Count(&count).Error)
	require.Zero(t, count)
	store.mu.Lock()
	require.Empty(t, store.objects)
	require.Empty(t, store.files)
	store.mu.Unlock()
}
