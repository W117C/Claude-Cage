import React, {
  lazy,
  Suspense,
  useEffect,
  useRef,
  useState,
  useImperativeHandle,
  forwardRef,
} from "react";
import { isMac, terminalModifier, shortcutKey } from "./platform.mjs";
import { installTerminalIme } from "./terminal-ime.mjs";
import { macTerminalEditingInput, terminalZoomAction } from "./workbench-shortcuts.mjs";
import { useAppearance } from "./appearance";
import { terminalTheme, systemCodeFont } from "./appearance-state.mjs";
import { Terminal } from "../.generated/xterm.mjs";
import { WebLinksAddon } from "@xterm/addon-web-links";
import { signInHistoryHint } from "./backend-message.mjs";
import { claudeLoginLink, isClaudeLoginLink } from "./terminal-login-link.mjs";
import { FitAddon } from "@xterm/addon-fit";
import { api, writeClipboard, nativeAvailable } from "./api";
import { runtimeSocketURL } from "./client-context.mjs";
import { readClipboardContent, transferFiles, hasFiles, imagePayload, sendImage } from "./image-transfer";
import { terminalClipboardText } from "./terminal-clipboard.mjs";
import { openTerminalStream } from "./terminal-stream.mjs";
import { sendFiles, shellFilePaths } from "./file-transfer";
import { RefreshCw } from "lucide-react";
import "@xterm/xterm/css/xterm.css";
import { useTranslation, translate } from "./interface-language.mjs";

const terminalAccountRequest = (path, options) => api("/cli" + path, options.body);

// The paused-session panel only renders while a session is paused, so it stays
// out of the first-load bundle instead of being preloaded with the workbench.
const PausedSession = lazy(() => import("./paused-session").then(module => ({ default: module.PausedSession })));

export function TerminalView(props) {
  const [opened, setOpened] = useState(props.visible);
  useEffect(() => { if (props.visible) setOpened(true); }, [props.visible]);
  const privateLogin = (props.session.terminalKind || props.session.kind) === "claude-login";
  if (!props.visible && (!opened || privateLogin)) return null;
  return <OpenedTerminalView {...props} />;
}

function OpenedTerminalView({ session, visible, focused = true, onStatus, onControls, onAccountChanged, onLoginTab, onContinued }) {
  const tr = useTranslation();
  const { appearance, theme, variant } = useAppearance();
  const box = useRef(),
    instance = useRef(),
    resizeTerminal = useRef(),
    socket = useRef();
  const [connected, setConnected] = useState(false),
    [screenReady, setScreenReady] = useState(false),
    [historyGap, setHistoryGap] = useState(false),
    [preparing, setPreparing] = useState(Boolean(session.cli_session_id && !session.closed));
  const revealStartup = useRef();
  const hostInput = useRef(false);
  hostInput.current = Boolean(session.host_input);
  const paused = useRef(false);
  paused.current = Boolean(session.paused);
  const replayingHistory = useRef(false);
  const discardInput = useRef(null);
  useEffect(() => {
    if (session.paused) discardInput.current?.();
    if (instance.current) instance.current.options.disableStdin = Boolean(session.paused || replayingHistory.current);
  }, [session.paused]);
  const sessionClosed = useRef(false);
  sessionClosed.current = Boolean(session.closed);
  const visibleRef = useRef(visible);
  visibleRef.current = visible;
  const focusedRef = useRef(focused);
  focusedRef.current = focused;
  const focusInput = () => {
    if (visibleRef.current && !hostInput.current && !paused.current && !sessionClosed.current)
      instance.current?.focus();
  };
  useEffect(() => {
    setConnected(false);
    setScreenReady(false);
    setHistoryGap(false);
    let disposed = false, emittingPaste = false, inputChain = Promise.resolve();
    let inputTimer = null, pendingInput = [], inputGeneration = 0;
    const clearPendingInput = () => {
      inputGeneration++;
      clearTimeout(inputTimer);
      inputTimer = null;
      pendingInput = [];
    };
    discardInput.current = clearPendingInput;
    const enqueue = (action) => {
      const result = inputChain.then(action);
      inputChain = result;
      const reset = () => { if (inputChain === result) inputChain = Promise.resolve(); };
      result.then(reset, reset);
      return result;
    };
    const activateLogin = async (_event, uri) => {
      if (disposed || !visibleRef.current || !focusedRef.current || !isClaudeLoginLink(uri)) return;
      try {
        const tab = await api(`/terminals/${session.id}/login-link`, { url: uri });
        if (!disposed && visibleRef.current && focusedRef.current) await onLoginTab?.(tab);
      } catch (error) { if (!disposed) onStatus(error.message); }
    };
    const terminal = new Terminal({
      disableStdin: paused.current,
      linkHandler: { activate(event, uri) {
        if (isClaudeLoginLink(uri)) return void activateLogin(event, uri);
        // Keep xterm's user confirmation for other explicit HTTP(S) links.
        if (window.confirm(translate("打开此终端链接？\n{0}", uri))) window.open(uri, "_blank", "noopener,noreferrer");
      } },
      fontFamily: theme.fonts.code || systemCodeFont,
      fontSize: appearance.codeFontSize,
      lineHeight: 1.3,
      cursorBlink: true,
      macOptionClickForcesSelection: true,
      minimumContrastRatio: 4.5,
      scrollback: 6000,
      theme: terminalTheme(theme, variant),
    });
    const fitter = new FitAddon();
    terminal.loadAddon(fitter);
    terminal.loadAddon(new WebLinksAddon(activateLogin, { urlRegex: claudeLoginLink }));
    terminal.open(box.current);
    const disposeIme = installTerminalIme(terminal);
    instance.current = terminal;
    let startupPending = Boolean(session.cli_session_id && !session.closed);
    let startupVisible = !startupPending;
    setPreparing(startupPending);
    const reveal = () => {
      if (disposed || startupVisible) return;
      startupVisible = true;
      clearTimeout(startupTimer);
      setPreparing(false);
    };
    revealStartup.current = reveal;
    // A stalled launch or login prompt must remain accessible. The output is
    // retained in xterm throughout preparation, including on reconnect.
    let startupTimer = startupPending ? setTimeout(reveal, 8000) : null;
    const painted = () => {
      if (disposed || startupPending || startupVisible) return;
      const buffer = terminal.buffer.active;
      const screen = Array.from({ length: terminal.rows }, (_, row) =>
        buffer.getLine(buffer.viewportY + row)?.translateToString(true) || "",
      ).join("").replace(/\s/g, "");
      // Channel registration can precede the TUI's final repaint. Reveal only
      // after the confirmation has left the visible screen.
      if (!screen.includes("WARNING:Loadingdevelopmentchannels")) reveal();
    };
    const startupRender = terminal.onRender(painted);
    let lastSize = null;
    const resize = () => {
      if (!visibleRef.current) return;
      try {
        fitter.fit();
        if (hostInput.current) {
          lastSize = null;
          return;
        }
        if (ws.readyState !== WebSocket.OPEN) return;
        const { cols, rows } = terminal;
        if (lastSize?.cols === cols && lastSize.rows === rows) return;
        ws.send(JSON.stringify({ type: "resize", cols, rows }));
        lastSize = { cols, rows };
      } catch {}
    };
    replayingHistory.current = false;
    let outputEnded = false;
    const ws = openTerminalStream({
      url: () => runtimeSocketURL(`/terminals/${session.id}/stream`),
      // xterm 6 exposes handler registration but no public parser position.
      // Use its actual state only at the replay/live boundary so split control
      // strings and UTF-8 C1 introducers need no second terminal parser.
      pendingControl() {
        const input = terminal._core._inputHandler;
        return input._parser.currentState !== input._parser.initialState || input._utf8Decoder.interim[0] === 0xc2;
      },
      ended: () => sessionClosed.current,
      control(state) {
        if (state.type === "terminal-end") outputEnded = true;
        if (state.type === "cli-startup") {
          startupPending = state.pending;
          if (startupPending && startupVisible) {
            startupVisible = false;
            setPreparing(true);
            clearTimeout(startupTimer);
            startupTimer = setTimeout(reveal, 8000);
          }
          terminal.refresh(0, terminal.rows - 1);
        }
      },
      write(data, historical, done) {
        replayingHistory.current = historical;
        terminal.options.disableStdin = historical || paused.current;
        let output = data;
        if (historical && (session.terminalKind || session.kind) === "claude-login") {
          const history = new TextDecoder().decode(data);
          if (history.trimEnd() === signInHistoryHint) {
            output = tr(signInHistoryHint) + history.slice(signInHistoryHint.length);
          }
        }
        terminal.write(output, () => {
          if (disposed) return;
          replayingHistory.current = false;
          terminal.options.disableStdin = paused.current;
          done();
        });
      },
      restore(mode, done) {
        setHistoryGap(mode === "gap");
        if (mode === "reset") {
          terminal.reset();
          done();
          return;
        }
        // End any partial control string and return to the normal screen.
        // DECSTR resets terminal modes without erasing its existing scrollback.
        replayingHistory.current = true;
        terminal.options.disableStdin = true;
        terminal.write("\x18\x1b\\\x1b[?1049l\x1b[!p\x1b[0m\r\n", () => {
          if (disposed) return;
          replayingHistory.current = false;
          terminal.options.disableStdin = paused.current;
          done();
        });
      },
      connection(active, parked) {
        if (disposed) return;
        if (!active) {
          clearPendingInput();
          lastSize = null;
        }
        setConnected(active);
        if (parked || (!active && !outputEnded && !sessionClosed.current)) {
          setScreenReady(false);
          terminal.blur();
        }
        if (!parked && !active) reveal();
      },
      ready() {
        if (disposed || !visibleRef.current) return;
        setScreenReady(true);
        resize();
      },
    });
    socket.current = ws;
    resizeTerminal.current = resize;
    const clipboardHandler = terminal.parser.registerOscHandler(52, async (data) => {
      if (disposed || replayingHistory.current || !visibleRef.current || !focusedRef.current || !box.current?.contains(document.activeElement)) return true;
      const text = terminalClipboardText(data);
      if (text === undefined) return true;
      try {
        await writeClipboard(text);
        if (!disposed) onStatus("已复制终端选中文本");
      } catch { if (!disposed) onStatus("无法写入本机剪贴板"); }
      return true;
    });
    const send = (data) => {
      if (hostInput.current || paused.current || !visibleRef.current || replayingHistory.current) return;
      if (disposed || ws.readyState !== WebSocket.OPEN) throw new Error("终端已断开，请重新连接后重试");
      // A redraw can produce several synchronous device replies. Preserve
      // byte order but send each event-loop batch as one PTY input message.
      pendingInput.push(data);
      if (inputTimer === null) inputTimer = setTimeout(() => {
        inputTimer = null;
        const data = pendingInput.join("");
        pendingInput = [];
        if (!disposed && visibleRef.current && !hostInput.current && !paused.current && ws.readyState === WebSocket.OPEN)
          ws.send(JSON.stringify({ type: "input", data }));
      }, 0);
    };
    terminal.onData((data) => {
      // Replayed history can contain DA/DSR/OSC queries; xterm's answers to
      // them belong to a past screen and would flood the shell's input.
      if (disposed || replayingHistory.current || paused.current || !visibleRef.current) return;
      const generation = inputGeneration;
      if (emittingPaste) send(data);
      else void enqueue(() => { if (generation === inputGeneration) send(data); }).catch(() => {});
    });
    const receive = (content) => {
      if (hostInput.current || paused.current) return;
      const generation = inputGeneration;
      const pasteAllowed = () => generation === inputGeneration && !disposed && visibleRef.current && focusedRef.current &&
        !hostInput.current && !paused.current && ws.readyState === WebSocket.OPEN;
      // Attach rejection immediately, even while another image is in flight.
      const ready = Promise.resolve(content).then(value => ({ value }), error => ({ error }));
      onStatus("正在传递剪贴板内容…");
      void enqueue(async () => {
        const { value, error } = await ready;
        if (error?.name === "NotAllowedError")
          throw new Error(translate("浏览器未允许读取剪贴板。图片可直接拖入画面；文本可在这里粘贴。"));
        if (error) throw error;
        if (!pasteAllowed()) throw new Error("终端已切换或断开，请重新粘贴");
        let text = value.text || "";
        if (value.files || value.fileSelection) {
          const result = await sendFiles(value, "terminal", session.id, { valid: pasteAllowed });
          text = shellFilePaths(result.paths);
        }
        if (value.png) {
          const result = await sendImage(value, "terminal", session.id, { valid: pasteAllowed });
          text = shellFilePaths([result.path]);
        }
        if (!pasteAllowed()) throw new Error("终端已切换，请回到原终端重新粘贴");
        // Honor xterm's bracketed-paste mode without enqueuing behind this job.
        emittingPaste = true;
        try { terminal.paste(text); } finally { emittingPaste = false; }
        onStatus(value.png || value.files || value.fileSelection ? "附件已保存到 Cage，路径已插入终端" : "已粘贴");
      }).catch((error) => { if (!disposed) onStatus(error.message); });
    };
    const host = box.current;
    const onPaste = (event) => {
      if (!visibleRef.current || !focusedRef.current) return;
      event.preventDefault(); event.stopImmediatePropagation();
      const files = transferFiles(event.clipboardData);
      if (files.length === 1 && files[0].type.startsWith("image/")) receive(imagePayload(files[0]));
      else if (files.length) receive({ files });
      else if (event.clipboardData?.types.includes("text/plain")) receive({ text: event.clipboardData.getData("text/plain") });
    };
    const onDragOver = (event) => {
      if (!visibleRef.current || !hasFiles(event.dataTransfer)) return;
      event.preventDefault(); event.dataTransfer.dropEffect = "copy";
    };
    const onDrop = (event) => {
      if (!visibleRef.current || !hasFiles(event.dataTransfer)) return;
      event.preventDefault(); event.stopPropagation();
      receive({ files: transferFiles(event.dataTransfer), kind: "drop" });
      terminal.focus();
    };
    host.addEventListener("paste", onPaste, true);
    host.addEventListener("dragover", onDragOver);
    host.addEventListener("drop", onDrop);
    const copySelection = () => {
      const text = terminal.getSelection();
      if (!text) {
        // Claude owns its TUI selection while mouse reporting is enabled. CSI-u
        // preserves Ctrl+Shift+C, which cannot be represented as plain Ctrl+C.
        if (terminal.modes.mouseTrackingMode !== "none")
          void enqueue(() => send("\x1b[99;6u")).catch(() => {});
        onStatus(terminal.modes.mouseTrackingMode === "none"
          ? translate("请先拖选要复制的终端文字")
          : translate("当前程序接管了鼠标。请按住 {0} 拖选文字，再复制。", isMac ? "Option" : "Shift"));
        return;
      }
      void writeClipboard(text)
        .then(() => onStatus("已复制终端选中文本"))
        .catch(() => onStatus("无法写入本机剪贴板"));
    };
    const onCopy = (event) => {
      if (!visibleRef.current || !focusedRef.current) return;
      event.preventDefault(); event.stopImmediatePropagation();
      const text = terminal.getSelection();
      if (text) event.clipboardData?.setData("text/plain", text);
      copySelection();
    };
    host.addEventListener("copy", onCopy, true);
    onControls?.({
      focus: focusInput,
      edit(action) {
        if (!visibleRef.current || !focusedRef.current || !box.current?.contains(document.activeElement)) return false;
        if (action === "copy") {
          copySelection();
          return true;
        }
        if (action === "paste") {
          receive(readClipboardContent());
          return true;
        }
        if (action === "selectAll") {
          terminal.selectAll();
          return true;
        }
        return false;
      },
    });
    terminal.attachCustomKeyEventHandler((event) => {
      // macOS can emit this keydown when switching input sources. Let the
      // following compositionend commit the text once, without an early flush.
      if (isMac && event.type === "keydown" && event.isComposing && event.key === "Unidentified" && event.keyCode === 0) {
        return false;
      }
      if (event.key === "Enter" && event.shiftKey && !event.metaKey && !event.ctrlKey && !event.altKey &&
          !event.isComposing && event.keyCode !== 229) {
        event.preventDefault();
        if (event.type === "keydown") {
          // Bracketed insertion adds a line inside shell/CLI editors. Programs
          // without paste mode receive the distinct CSI-u Shift+Enter key.
          void enqueue(() => send(terminal.modes.bracketedPasteMode
            ? "\x1b[200~\n\x1b[201~" : "\x1b[13;2u")).catch(() => {});
        }
        return false;
      }
      if (event.type !== "keydown") return true;
      const editingInput = macTerminalEditingInput(event, terminal.buffer.active.type);
      if (editingInput !== null) {
        event.preventDefault();
        terminal.input(editingInput, true);
        return false;
      }
      const key = shortcutKey(event);
      const claudeImagePaste = ((session.terminalKind || session.kind) === "claude" || session.cli_session_id) &&
        event.ctrlKey && !event.metaKey && !event.altKey && !event.shiftKey && key === "v";
      if (claudeImagePaste) {
        // In a browser Ctrl+V must not reach Claude as a literal ^V. Without
        // clipboard access, leave the native paste event for onPaste.
        if (!nativeAvailable() && !navigator.clipboard?.read) return false;
        event.preventDefault();
        receive(readClipboardContent());
        return false;
      }
      if (!terminalModifier(event)) return true;
      if (key === "c") {
        event.preventDefault();
        copySelection();
        return false;
      }
      if (key === "v") {
        // Native paste events may be absent when the shortcut key is non-Latin.
        if (!nativeAvailable() && event.key.toLowerCase() === "v") return true;
        event.preventDefault();
        receive(readClipboardContent());
        return false;
      }
      if (key === "a") {
        event.preventDefault();
        terminal.selectAll();
        return false;
      }
      const zoom = terminalZoomAction(event);
      if (zoom) {
        event.preventDefault();
        terminal.options.fontSize = zoom === "reset"
          ? appearance.codeFontSize
          : Math.max(10, Math.min(26, terminal.options.fontSize + (zoom === "out" ? -1 : 1)));
        resize();
        return false;
      }
      return isMac ? false : true;
    });
    const observer = new ResizeObserver(resize);
    observer.observe(box.current);
    ws.setVisible(visibleRef.current);
    return () => {
      disposed = true;
      discardInput.current = null;
      clearPendingInput();
      clearTimeout(startupTimer);
      revealStartup.current = null;
      startupRender.dispose();
      clipboardHandler.dispose();
      host.removeEventListener("paste", onPaste, true);
      host.removeEventListener("copy", onCopy, true);
      host.removeEventListener("dragover", onDragOver);
      host.removeEventListener("drop", onDrop);
      onControls?.(null);
      observer.disconnect();
      ws.close();
      socket.current = null;
      resizeTerminal.current = null;
      disposeIme?.();
      terminal.dispose();
      instance.current = null;
    };
  }, [session.id, session.cli_session_id]);
  useEffect(() => {
    socket.current?.setVisible(visible);
    if (visible) {
      if (socket.current?.readyState !== WebSocket.OPEN) return;
      resizeTerminal.current?.();
      // xterm cannot take focus until React has revealed the host. A control
      // the user focused while waiting for the screen keeps its keyboard input.
      if (focused && screenReady && !preparing && document.activeElement === document.body) focusInput();
    }
  }, [visible, focused, preparing, screenReady, session.host_input, session.paused]);
  useEffect(() => {
    if (!instance.current) return;
    instance.current.options.theme = terminalTheme(theme, variant);
    instance.current.options.fontFamily = theme.fonts.code || systemCodeFont;
    instance.current.options.fontSize = appearance.codeFontSize;
    resizeTerminal.current?.();
  }, [theme, variant, appearance.codeFontSize]);
  return (
    <div className={`terminal-view ${visible ? "" : "concealed"}`} onClick={event => {
      if (event.target === event.currentTarget || event.target === box.current || event.target === instance.current?.textarea)
        focusInput();
    }}>
      {session.workspace_notice && <p className="connection-banner" role="status">{session.workspace_notice}</p>}
      {visible && session.paused && (
        <Suspense fallback={null}>
          <PausedSession id={session.cli_session_id} request={terminalAccountRequest} onContinued={onContinued} disabled={!connected} />
        </Suspense>
      )}
      {session.host_input && <p className="connection-banner" role="status">{tr("正在本机终端输入。关闭本机终端后可在这里继续。")}</p>}
      {historyGap && <p className="connection-banner" role="status">{tr("隐藏期间的输出超过回放上限，已接回最近的终端输出。")}</p>}
      <div className={`terminal-host ${preparing || !screenReady ? "terminal-preparing" : ""}`} ref={box} aria-hidden={preparing || !screenReady || undefined} />
      {preparing && (
        <div className="terminal-startup" role="status">
          <span>{tr("正在准备 Claude 会话…")}</span>
          <button onClick={() => revealStartup.current?.()}>{tr("显示启动过程")}</button>
        </div>
      )}
      {(!connected || (!screenReady && !preparing)) && (
        <div className="terminal-note">
          {session.closed
            ? session.login_notice ? tr(session.login_notice) : tr("终端会话已结束。可点击项目右侧的终端图标新建终端。")
            : tr("正在连接终端…")}
          {!session.closed && !connected && (
            <button onClick={() => { setScreenReady(false); socket.current?.reconnect(); }}>
              <RefreshCw size={13} />
              {tr("重新连接")}
            </button>
          )}
        </div>
      )}
    </div>
  );
}
