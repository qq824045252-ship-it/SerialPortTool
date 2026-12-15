package app

import (
	"fmt"

	"github.com/servi/SerialPortTool/internal/recording"
)

// CheckDuckDB inspects the mirror derived from the current recording path and
// reports whether it contains sample rows. The query runs off the UI thread:
// opening a large database can take long enough to be visible as a stall.
//
// The check is intentionally explicit rather than automatic. A recording can
// legitimately have no mirror (missing duckdb.dll, locked file), and the JSONL
// file remains the source of truth in every case.
func (m *Model) CheckDuckDB() {
	if m.recording.duckdbCheckBusy {
		return
	}
	if m.recording.active != nil || m.recording.closing != nil {
		m.recording.duckdbCheck = "请先停止并保存录制，再检查 DuckDB（写入期间文件被锁定）"
		m.recording.duckdbCheckOK = false
		return
	}
	path := recording.DuckDBPath(m.recording.Path)
	m.recording.duckdbCheckBusy = true
	m.recording.duckdbCheckOK = true
	m.recording.duckdbCheck = "正在检查 DuckDB：" + path
	go func() {
		stats, err := recording.InspectDuckDB(path)
		m.Updater(func() {
			m.recording.duckdbCheckBusy = false
			m.applyDuckDBStats(stats, err)
		})
	}()
}

func (m *Model) applyDuckDBStats(stats recording.DuckDBStats, err error) {
	status := stats.Status
	if status == "" {
		status = "未知"
	}
	switch {
	case err != nil:
		m.recording.duckdbCheckOK = false
		m.recording.duckdbCheck = "DuckDB 检查失败：" + err.Error()
	case !stats.Exists:
		m.recording.duckdbCheckOK = false
		m.recording.duckdbCheck = fmt.Sprintf("DuckDB 文件不存在：%s（仅 JSONL 可用；录制时 duckdb.dll 可能缺失）", stats.Path)
	case stats.Samples == 0:
		m.recording.duckdbCheckOK = false
		m.recording.duckdbCheck = fmt.Sprintf("DuckDB 文件存在但没有样本行：%s（会话 %d，状态 %s）", stats.Path, stats.Sessions, status)
	default:
		m.recording.duckdbCheckOK = true
		m.recording.duckdbCheck = fmt.Sprintf("DuckDB 有数据：样本 %d 行 · 会话 %d · 最近状态 %s · %s", stats.Samples, stats.Sessions, status, stats.Path)
	}
}
