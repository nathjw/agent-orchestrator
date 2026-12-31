package httpd

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/workqueue"
	"github.com/stretchr/testify/require"
)

type cancelDownloadWriter struct {
	*httptest.ResponseRecorder
	cancel context.CancelFunc
}

func (w *cancelDownloadWriter) Write(data []byte) (int, error) {
	n, err := w.ResponseRecorder.Write(data)
	w.cancel()
	return n, err
}

func TestAndroidQueueAttachment(t *testing.T) {
	ctx := t.Context()
	s, st, lan, phoneToken, desktopToken := queueServer(t)
	phone, desktop := queueClient(t, lan, phoneToken), queueClient(t, lan, desktopToken)
	require.NoError(t, st.UpsertProject(ctx, domain.ProjectRecord{ID: "other", Path: t.TempDir(), RegisteredAt: time.Now()}))
	view, err := s.View(ctx, "lab")
	require.NoError(t, err)
	lane := view.Lanes[0].ID
	brief := strings.Repeat("# Trail\n", 68*1024/8)
	replacement := strings.Repeat("# Ridge\n", 68*1024/8)
	upload := func(text string) string {
		return fmt.Sprintf(`{"name":"plan.md","mimeType":"text/markdown","data":%q}`, base64.StdEncoding.EncodeToString([]byte(text)))
	}
	get := func(id string) domain.WorkQueueItem {
		t.Helper()
		var result struct{ Item domain.WorkQueueItem }
		require.NoError(t, json.Unmarshal(phone("GET", "/items/"+id, "", 200), &result))
		return result.Item
	}
	create := func(id, files string) domain.WorkQueueItem {
		t.Helper()
		desktop("POST", "/items", fmt.Sprintf(`{"title":"Trail","prompt":"Review","clientRequestId":%q,"laneId":%q,"draft":true,"attachments":[%s]}`, id, lane, files), 201)
		return get("wq-" + id)
	}
	item := create("plan", upload(brief)+","+upload("removed"))
	other := create("other", upload(replacement))
	require.True(t, item.Draft)
	require.Empty(t, item.LeadSessionID)
	first := item.Attachments[0]
	require.EqualValues(t, 68<<10, first.Bytes)

	path := func(row domain.WorkQueueItem, ref string) string {
		q := url.Values{"createdAt": {row.CreatedAt.Format(time.RFC3339Nano)}, "revision": {strconv.FormatInt(row.Revision, 10)}, "attachmentId": {ref}}
		return "/api/v1/projects/lab/work-queue/items/" + row.ID + "/attachment?" + q.Encode()
	}
	request := func(token, target, origin string, status int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest("GET", target, nil)
		req.Header.Set("X-AO-Expected-Host-ID", "test-lab")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		res := httptest.NewRecorder()
		lan.ServeHTTP(res, req)
		require.Equal(t, status, res.Code)
		if status != 200 {
			require.Empty(t, res.Header().Get("ETag"))
			require.False(t, bytes.Contains(res.Body.Bytes(), []byte("# Trail")))
		}
		return res
	}
	download := func(row domain.WorkQueueItem, want string) {
		t.Helper()
		res := request(phoneToken, path(row, row.Attachments[0].Path), "", 200)
		h := res.Header()
		require.Equal(t, "application/octet-stream", h.Get("Content-Type"))
		require.Equal(t, "attachment", h.Get("Content-Disposition"))
		require.Equal(t, "nosniff", h.Get("X-Content-Type-Options"))
		require.Contains(t, h.Get("Content-Security-Policy"), "sandbox")
		require.Equal(t, "no-store", h.Get("Cache-Control"))
		require.Equal(t, strconv.Itoa(len(want)), h.Get("Content-Length"))
		require.Equal(t, fmt.Sprintf(`"%x"`, sha256.Sum256([]byte(want))), h.Get("ETag"))
		require.True(t, bytes.Equal(res.Body.Bytes(), []byte(want)))
	}
	before := desktop("GET", "", "", 200)
	seq, err := st.LatestSeq(ctx)
	require.NoError(t, err)
	valid := path(item, first.Path)
	request("", valid, "", 401)
	request(phoneToken, valid, "https://outside.invalid", 403)
	download(item, brief)
	cancelCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	req := httptest.NewRequestWithContext(cancelCtx, "GET", valid, nil)
	req.Header.Set("Authorization", "Bearer "+phoneToken)
	req.Header.Set("X-AO-Expected-Host-ID", "test-lab")
	partial := &cancelDownloadWriter{httptest.NewRecorder(), cancel}
	lan.ServeHTTP(partial, req)
	require.Equal(t, 200, partial.Code)
	require.Positive(t, partial.Body.Len())
	require.Less(t, partial.Body.Len(), len(brief))
	download(other, replacement)
	request(phoneToken, strings.Replace(valid, "/lab/", "/other/", 1), "", 404)
	request(phoneToken, strings.Replace(valid, item.ID, "wq-absent", 1), "", 404)
	request(phoneToken, path(other, first.Path), "", 404)
	wrong := item
	wrong.CreatedAt = item.CreatedAt.Add(time.Second)
	request(phoneToken, path(wrong, first.Path), "", 409)
	invalid := item
	invalid.Revision = 0
	for _, bad := range []string{
		path(item, "../plan.md"), path(item, ""), path(item, "https://outside.invalid"),
		path(invalid, first.Path), valid + "&revision=1", valid + "&dir=elsewhere", strings.Split(valid, "?")[0],
	} {
		request(phoneToken, bad, "", 400)
	}
	after, err := st.LatestSeq(ctx)
	require.NoError(t, err)
	require.Equal(t, seq, after)
	require.True(t, bytes.Equal(before, desktop("GET", "", "", 200)), "Desktop queue response changed")
	require.Equal(t, item, get(item.ID))
	require.False(t, bytes.Contains(before, []byte(base64.StdEncoding.EncodeToString([]byte(brief)))))

	edit := func(row domain.WorkQueueItem, file string) domain.WorkQueueItem {
		t.Helper()
		desktop("PUT", "/items/"+row.ID, fmt.Sprintf(`{"title":"Updated","laneId":%q,"prompt":"Check","revision":%d,"draft":false,"attachments":[%s]}`, lane, row.Revision, file), 200)
		return get(row.ID)
	}
	retained := edit(item, fmt.Sprintf(`{"path":%q}`, first.Path))
	require.False(t, retained.Draft)
	request(phoneToken, valid, "", 409)
	request(phoneToken, path(retained, item.Attachments[1].Path), "", 404)
	download(retained, brief)
	updated := edit(retained, upload(replacement))
	require.Equal(t, other.Attachments[0], updated.Attachments[0])
	request(phoneToken, path(retained, first.Path), "", 409)
	request(phoneToken, path(updated, first.Path), "", 404)
	download(updated, replacement)
	desktop("DELETE", "/items/"+other.ID+fmt.Sprintf("?revision=%d", other.Revision), "", 200)
	request(phoneToken, path(other, other.Attachments[0].Path), "", 404)
	download(updated, replacement)

	view, err = s.View(ctx, "lab")
	require.NoError(t, err)
	desktop("PUT", "", fmt.Sprintf(`{"revision":%d,"running":true}`, view.Queue.Revision), 202)
	now := time.Now().UTC()
	active, ok, err := st.ClaimWorkQueueItem(ctx, "lab", "claim", "dispatch", now)
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, updated.ID, active.ID)
	request(phoneToken, path(updated, updated.Attachments[0].Path), "", 409)
	download(get(active.ID), replacement)
	active.State, active.Phase, active.Outcome, active.CompletedAt = "completed", "completed", "cancelled", &now
	require.NoError(t, st.UpdateWorkQueueItem(ctx, active))
	download(get(active.ID), replacement)

	files := []workqueue.AttachmentInput{{Name: "large.txt", Content: make([]byte, (16<<20)+1), Ext: ".txt"}}
	large, err := s.Create(ctx, "lab", workqueue.ItemInput{ClientRequestID: "large", Title: "Large file", Prompt: "Read", LaneID: lane, Attachments: &files})
	require.NoError(t, err)
	target := path(large, large.Attachments[0].Path)
	res := request(phoneToken, target, "", 400)
	require.Contains(t, res.Body.String(), "WORK_QUEUE_ATTACHMENT_TOO_LARGE")
	request(phoneToken, target+"&original=true&original=false", "", 400)
	request(phoneToken, target+"&original=invalid", "", 400)
	res = request(phoneToken, target+"&original=true", "", 200)
	require.True(t, bytes.Equal(files[0].Content, res.Body.Bytes()))

	data := make([]byte, (16<<20)+1)
	copy(data, "%PDF-1.7")
	files[0] = workqueue.AttachmentInput{Name: "survey.pdf", Content: data, Ext: ".pdf", MimeType: "application/pdf"}
	pdf, err := s.Create(ctx, "lab", workqueue.ItemInput{ClientRequestID: "pdf", Title: "PDF", Prompt: "Read", LaneID: lane, Attachments: &files})
	require.NoError(t, err)
	res = request(phoneToken, path(pdf, pdf.Attachments[0].Path), "", 200)
	require.Equal(t, fmt.Sprintf(`"%x"`, sha256.Sum256(data)), res.Header().Get("ETag"))
	require.True(t, bytes.Equal(data, res.Body.Bytes()))
}
