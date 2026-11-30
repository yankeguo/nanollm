package main

import (
	"bytes"
	"errors"
	"log"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

func TestGormCallLoggerFileCountIsInsertedWithoutUpdate(t *testing.T) {
	db := openCallLoggerTestDB(t)
	var statements bytes.Buffer
	db = db.Session(&gorm.Session{Logger: gormlogger.New(log.New(&statements, "", 0), gormlogger.Config{LogLevel: gormlogger.Info})})
	store := newFakeCallDetailStore()
	logger := newGormCallLogger(db, store)
	_, b64, _ := testPNG()
	logger.Record(CallRecord{
		Model: "fast", Provider: "primary", ResponseMode: responseModeJSON, HTTPStatus: 200,
		RequestJSON:  []byte(`{"model":"fast","image":"data:image/png;base64,` + b64 + `"}`),
		ResponseJSON: []byte(`{"ok":true}`),
	})

	var call LLMCallIndex
	require.NoError(t, db.First(&call).Error)
	require.Equal(t, 1, call.FileCount, "file_count is the number of extracted attachment descriptors")
	require.NotContains(t, strings.ToUpper(statements.String()), "UPDATE", "file_count belongs in the initial INSERT, not a second round trip")
}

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
