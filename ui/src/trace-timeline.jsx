import React, { useEffect, useState } from "react";

const VALID_STATUSES = new Set(["ok", "timeout", "failed"]);
const TERMINAL_OUTCOMES = new Set(["completed", "failed"]);
const POLL_INTERVAL_MS = 2000;

const STATUS_META = {
  ok: { icon: "●", color: "var(--ok, #16a34a)", fill: "rgba(22, 163, 74, 0.22)", border: "rgba(22, 163, 74, 0.45)" },
  timeout: { icon: "!", color: "var(--warn, #d97706)", fill: "rgba(217, 119, 6, 0.25)", border: "rgba(217, 119, 6, 0.65)" },
  failed: { icon: "✕", color: "var(--danger, #dc2626)", fill: "rgba(220, 38, 38, 0.24)", border: "rgba(220, 38, 38, 0.7)" },
};

function normalizeStatus(status) {
  return VALID_STATUSES.has(status) ? status : "ok";
}

function formatSeconds(ms) {
  const safe = Number.isFinite(ms) && ms > 0 ? ms : 0;
  return `${(safe / 1000).toFixed(1)}s`;
}

// buildTimelineModel turns the raw F3 contract into display rows without
// reordering backend segments or plugin_connect children.
export function buildTimelineModel(timeline) {
  if (!Array.isArray(timeline?.segments) || timeline.segments.length === 0) {
    return null;
  }
  const outcome = typeof timeline.outcome === "string" ? timeline.outcome : "";
  const isTerminal = TERMINAL_OUTCOMES.has(outcome);
  const rawTotal = Number.isFinite(timeline.total_ms) && timeline.total_ms >= 0 ? timeline.total_ms : null;
  const segments = timeline.segments.map((seg, index) => {
    const ms = Number.isFinite(seg?.ms) && seg.ms > 0 ? seg.ms : 0;
    const status = normalizeStatus(seg?.status);
    return {
      key: typeof seg?.key === "string" && seg.key ? seg.key : `segment-${index}`,
      label: typeof seg?.label === "string" ? seg.label : String(seg?.key ?? ""),
      ms,
      weight: Math.max(ms, 1),
      status,
      error: typeof seg?.error === "string" ? seg.error : "",
      isLast: index === timeline.segments.length - 1,
    };
  });
  const totalWeight = segments.reduce((sum, seg) => sum + seg.weight, 0);
  const sumMS = segments.reduce((sum, seg) => sum + seg.ms, 0);
  const totalMS = rawTotal ?? sumMS;
  const pluginRaw = Array.isArray(timeline.children?.plugin_connect) ? timeline.children.plugin_connect : [];
  const pluginChildren = pluginRaw.map((item, index) => ({
    name: typeof item?.name === "string" && item.name ? item.name : `plugin-${index}`,
    ms: Number.isFinite(item?.ms) && item.ms > 0 ? item.ms : 0,
    status: normalizeStatus(item?.status),
    error: typeof item?.error === "string" ? item.error : "",
  }));
  const failedPluginNames = pluginChildren
    .filter(child => child.status !== "ok")
    .map(child => child.name);
  const totalPrefix = outcome === "failed" ? "≥" : "";
  const outcomeText = isTerminal ? outcome : "…";
  return {
    task: typeof timeline.task === "string" && timeline.task ? timeline.task : "task_start",
    outcome,
    isTerminal,
    totalMS,
    totalLabel: `总 ${totalPrefix}${formatSeconds(totalMS)}`,
    outcomeText,
    segments,
    totalWeight,
    pluginChildren,
    hasFailedPluginChildren: failedPluginNames.length > 0,
    failedPluginNames,
  };
}

export default function TraceTimeline({ initialTimeline, loadTimeline }) {
  const [timeline, setTimeline] = useState(initialTimeline ?? null);
  const [expandedAll, setExpandedAll] = useState(false);
  const [selectedSegment, setSelectedSegment] = useState("");
  const [selectedChild, setSelectedChild] = useState("");

  useEffect(() => {
    setTimeline(initialTimeline ?? null);
  }, [initialTimeline]);

  const outcome = typeof timeline?.outcome === "string" ? timeline.outcome : "";
  const shouldPoll = Boolean(typeof loadTimeline === "function" && timeline?.segments?.length > 0 && !TERMINAL_OUTCOMES.has(outcome));

  useEffect(() => {
    if (!shouldPoll) return undefined;
    let active = true;
    const poll = () => {
      Promise.resolve(loadTimeline())
        .then(value => {
          if (active && value?.timeline?.segments?.length > 0) {
            setTimeline(value.timeline);
          }
        })
        .catch(() => {});
    };
    const timer = setInterval(poll, POLL_INTERVAL_MS);
    return () => {
      active = false;
      clearInterval(timer);
    };
  }, [shouldPoll, loadTimeline]);

  const model = buildTimelineModel(timeline);
  if (!model) return null;

  const visibleChildren = expandedAll
    ? model.pluginChildren
    : model.pluginChildren.filter(child => child.status !== "ok");

  return (
    <div
      className="trace-timeline"
      data-testid="trace-timeline"
      aria-label="任务编排时间线"
      style={{
        marginTop: 14,
        marginBottom: 14,
        padding: "12px 14px",
        borderRadius: 10,
        border: "1px solid var(--border, rgba(128, 128, 128, 0.25))",
        background: "var(--surface-subtle, rgba(128, 128, 128, 0.05))",
      }}
    >
      <div style={{ display: "flex", alignItems: "baseline", justifyContent: "space-between", gap: 12, marginBottom: 10 }}>
        <strong style={{ fontSize: 13 }}>任务编排时间线</strong>
        <span style={{ fontSize: 18, fontWeight: 600, fontVariantNumeric: "tabular-nums" }}>
          {model.totalLabel}
          <span style={{ fontSize: 12, fontWeight: 400, opacity: 0.72, marginLeft: 8 }}>· {model.outcomeText}</span>
        </span>
      </div>

      <div
        data-testid="trace-timeline-bar"
        role="img"
        aria-label={model.segments.map(seg => `${seg.label} ${formatSeconds(seg.ms)} ${seg.status}`).join("，")}
        style={{
          display: "flex",
          width: "100%",
          gap: 0,
          boxSizing: "border-box",
          borderRadius: 6,
          overflow: "hidden",
          border: "1px solid var(--border, rgba(128, 128, 128, 0.28))",
          minHeight: 26,
        }}
      >
        {model.segments.map(seg => {
          const meta = STATUS_META[seg.status];
          const label = `${seg.label} · ${formatSeconds(seg.ms)} · ${seg.status}${seg.error ? ` — ${seg.error}` : ""}`;
          return (
            <button
              key={seg.key}
              type="button"
              data-testid={`trace-segment-bar-${seg.key}`}
              data-status={seg.status}
              title={label}
              onClick={() => {
                if (seg.error) {
                  setSelectedSegment(prev => (prev === seg.key ? "" : seg.key));
                }
              }}
              style={{
                flex: `${seg.weight} 1 0%`,
                minWidth: 0,
                margin: 0,
                padding: "0 6px",
                boxSizing: "border-box",
                border: "none",
                borderRight: seg.isLast ? "none" : `1px solid ${meta.border}`,
                background: meta.fill,
                color: "inherit",
                fontSize: 11,
                fontVariantNumeric: "tabular-nums",
                whiteSpace: "nowrap",
                overflow: "hidden",
                textOverflow: "ellipsis",
                cursor: seg.error ? "pointer" : "default",
                display: "flex",
                alignItems: "center",
                justifyContent: "center",
                gap: 4,
              }}
            >
              {seg.status !== "ok" && <span aria-hidden="true" style={{ color: meta.color, fontWeight: 700 }}>{meta.icon}</span>}
              <span>{formatSeconds(seg.ms)}</span>
              {!model.isTerminal && seg.isLast && <span aria-hidden="true">…</span>}
            </button>
          );
        })}
      </div>

      <ul style={{ listStyle: "none", margin: "10px 0 0", padding: 0, display: "grid", gap: 6 }}>
        {model.segments.map(seg => {
          const meta = STATUS_META[seg.status];
          const isPluginSegment = seg.key === "plugin_connect" && model.pluginChildren.length > 0;
          const showSegmentError = Boolean(seg.error && (seg.status !== "ok" || selectedSegment === seg.key));
          return (
            <li
              key={seg.key}
              data-testid={`trace-segment-row-${seg.key}`}
              data-status={seg.status}
              style={{
                borderRadius: 6,
                padding: "5px 8px",
                border: seg.status !== "ok" ? `1px solid ${meta.border}` : "1px solid transparent",
                background: seg.status !== "ok" ? "rgba(220, 38, 38, 0.06)" : "transparent",
              }}
            >
              <div
                style={{
                  display: "flex",
                  alignItems: "center",
                  gap: 8,
                  fontSize: 12,
                  cursor: seg.error ? "pointer" : "default",
                }}
                onClick={() => {
                  if (seg.error) {
                    setSelectedSegment(prev => (prev === seg.key ? "" : seg.key));
                  }
                }}
              >
                <span aria-hidden="true" style={{ color: meta.color, width: 12, textAlign: "center", fontWeight: 700 }}>{meta.icon}</span>
                <span style={{ flex: 1, minWidth: 0 }}>{seg.label}</span>
                {isPluginSegment && (
                  <button
                    type="button"
                    data-testid="trace-toggle-plugin-children"
                    aria-expanded={expandedAll}
                    onClick={event => {
                      event.stopPropagation();
                      setExpandedAll(prev => !prev);
                    }}
                    style={{
                      fontSize: 11,
                      padding: "1px 6px",
                      borderRadius: 999,
                      border: "1px solid var(--border, rgba(128, 128, 128, 0.35))",
                      background: "transparent",
                      color: "inherit",
                      cursor: "pointer",
                    }}
                  >
                    {model.pluginChildren.length} {expandedAll ? "收起" : "展开"}
                  </button>
                )}
                <span style={{ fontVariantNumeric: "tabular-nums", minWidth: 44, textAlign: "right" }}>
                  {formatSeconds(seg.ms)}
                  {!model.isTerminal && seg.isLast ? " …" : ""}
                </span>
                <span style={{ color: meta.color, fontWeight: seg.status === "ok" ? 400 : 600, minWidth: 52, textAlign: "right" }}>
                  {seg.status}
                </span>
              </div>

              {showSegmentError && (
                <div
                  title={seg.error}
                  style={{
                    marginTop: 3,
                    marginLeft: 20,
                    fontSize: 11,
                    color: meta.color,
                    whiteSpace: "nowrap",
                    overflow: "hidden",
                    textOverflow: "ellipsis",
                  }}
                >
                  {seg.error}
                </div>
              )}

              {isPluginSegment && visibleChildren.length > 0 && (
                <ul
                  data-testid="trace-plugin-children"
                  style={{ listStyle: "none", margin: "6px 0 0 20px", padding: 0, display: "grid", gap: 4 }}
                >
                  {visibleChildren.map(child => {
                    const childMeta = STATUS_META[child.status];
                    const showChildError = Boolean(child.error && (child.status !== "ok" || selectedChild === child.name));
                    return (
                      <li
                        key={child.name}
                        data-testid={`trace-plugin-child-${child.name}`}
                        data-status={child.status}
                        onClick={() => {
                          if (child.error) {
                            setSelectedChild(prev => (prev === child.name ? "" : child.name));
                          }
                        }}
                        style={{
                          fontSize: 11.5,
                          cursor: child.error ? "pointer" : "default",
                        }}
                      >
                        <div style={{ display: "flex", alignItems: "center", gap: 8 }}>
                          <span aria-hidden="true" style={{ opacity: 0.55 }}>└</span>
                          <span aria-hidden="true" style={{ color: childMeta.color, fontWeight: 700 }}>{childMeta.icon}</span>
                          <span style={{ minWidth: 110 }}>{child.name}</span>
                          <span style={{ fontVariantNumeric: "tabular-nums", minWidth: 42, textAlign: "right" }}>{formatSeconds(child.ms)}</span>
                          <span style={{ color: childMeta.color, fontWeight: child.status === "ok" ? 400 : 600, minWidth: 50 }}>{child.status}</span>
                          {showChildError && (
                            <span
                              title={child.error}
                              style={{
                                flex: 1,
                                minWidth: 0,
                                opacity: 0.82,
                                whiteSpace: "nowrap",
                                overflow: "hidden",
                                textOverflow: "ellipsis",
                              }}
                            >
                              {child.error}
                            </span>
                          )}
                        </div>
                      </li>
                    );
                  })}
                </ul>
              )}
            </li>
          );
        })}
      </ul>
    </div>
  );
}
