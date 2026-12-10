package store_test

import (
	"context"
	"testing"

	"github.com/Liyu199808/compu-platform/internal/store"
	"github.com/Liyu199808/compu-platform/internal/testutil"
)

const validTime = "2026-12-10T10:00:00Z"

func insertRawUser(t *testing.T, db *store.DB, id string) {
	t.Helper()
	if _, err := db.SQLDB().Exec(
		`INSERT INTO users(id, username, password_hash, role, email, email_notify, created_at)
		 VALUES(?, ?, 'h', 'USER', NULL, 0, ?)`, id, id, validTime,
	); err != nil {
		t.Fatalf("插入用户失败：%v", err)
	}
}

func TestSessionByTokenHashMalformedTime(t *testing.T) {
	db := testutil.NewTestStore(t)
	insertRawUser(t, db, "u-malformed")

	insert := func(token, created, expires, seen string) {
		t.Helper()
		if _, err := db.SQLDB().Exec(
			`INSERT INTO sessions(token_hash,user_id,created_at,expires_at,last_seen_at) VALUES(?,?,?,?,?)`,
			token, "u-malformed", created, expires, seen,
		); err != nil {
			t.Fatalf("插入会话失败：%v", err)
		}
	}
	insert("bad-created", "bad", validTime, validTime)
	insert("bad-expires", validTime, "bad", validTime)
	insert("bad-seen", validTime, validTime, "bad")

	for _, token := range []string{"bad-created", "bad-expires", "bad-seen"} {
		if _, err := db.SessionByTokenHash(context.Background(), token); err == nil {
			t.Fatalf("%s 应返回解析错误", token)
		}
	}
}

func TestGetTaskMalformedTime(t *testing.T) {
	db := testutil.NewTestStore(t)
	insertRawUser(t, db, "u-taskmal")

	insertTask := func(id, created string, started, finished any) {
		t.Helper()
		if _, err := db.SQLDB().Exec(
			`INSERT INTO tasks(id,owner_id,name,gpu_count,status,node_name,duration_sec,
			                   created_at,started_at,finished_at,fail_reason)
			 VALUES(?,?,?,?,?,NULL,NULL,?,?,?,NULL)`,
			id, "u-taskmal", "job", 1, "RUNNING", created, started, finished,
		); err != nil {
			t.Fatalf("插入任务失败：%v", err)
		}
	}
	insertTask("bad-task-created", "bad", nil, nil)
	insertTask("bad-task-started", validTime, "bad", nil)
	insertTask("bad-task-finished", validTime, validTime, "bad")

	for _, id := range []string{"bad-task-created", "bad-task-started", "bad-task-finished"} {
		if _, err := db.GetTask(context.Background(), id); err == nil {
			t.Fatalf("%s 应返回解析错误", id)
		}
	}
}

func TestListEventsMalformedTime(t *testing.T) {
	db := testutil.NewTestStore(t)
	insertRawUser(t, db, "u-eventmal")
	if _, err := db.SQLDB().Exec(
		`INSERT INTO tasks(id,owner_id,name,gpu_count,status,created_at)
		 VALUES('event-task','u-eventmal','job',1,'QUEUED',?)`, validTime,
	); err != nil {
		t.Fatalf("插入任务失败：%v", err)
	}
	if _, err := db.SQLDB().Exec(
		`INSERT INTO task_events(task_id,actor_id,type,detail,created_at)
		 VALUES('event-task','u-eventmal','SUBMITTED','x','bad')`,
	); err != nil {
		t.Fatalf("插入事件失败：%v", err)
	}
	if _, err := db.ListEvents(context.Background(), "event-task"); err == nil {
		t.Fatal("非法事件时间应返回解析错误")
	}
}

func TestOpenRejectsInvalidPaths(t *testing.T) {
	if _, err := store.Open(""); err == nil {
		t.Fatal("空路径应报错")
	}
	if _, err := store.Open(t.TempDir()); err == nil {
		t.Fatal("目录路径应报错")
	}
}
