import React, {
  lazy,
  Suspense,
  useEffect,
  useRef,
  useState,
  useImperativeHandle,
  forwardRef,
} from "react";
import { api } from "./api";
import { runtimeSocketURL } from "./client-context.mjs";
import { prepareClipboardPaste, sendImage } from "./image-transfer";
import { sendFiles } from "./file-transfer";
import { installRemoteInput } from "./remote-input";
import { desktopInputChannel } from "./desktop-input-channel.mjs";
import { desktopTextInput } from "./desktop-text-input.mjs";
import { useWindowVisibility } from "./window-visibility";
import { DisplaySizeWarning } from "./display-size-warning";
import { followDisplaySize, limitDisplayHandshake } from "./remote-display.mjs";
import { guestKeys } from "./guest-keys.mjs";
import { RefreshCw } from "lucide-react";
import { translate } from "./interface-language.mjs";

// The noVNC client is only needed once a remote browser or desktop surface is
// actually streamed, so it stays out of the first-load bundle.
const loadRFB = () => import("../.generated/novnc/core/rfb.js").then(module => module.default);

// The terminal (xterm.js) is only needed once a terminal tab is opened, so the
// whole terminal view — and xterm.js with it — loads on first use.
const LazyTerminalView = lazy(() => import("./terminal-view").then(module => ({ default: module.TerminalView })));

export function TerminalView(props) {
  return (
    <Suspense fallback={null}>
      <LazyTerminalView {...props} />
    </Suspense>
  );
}

export const RemoteView = forwardRef(function RemoteView(
  { visible, retainWhileHidden = false, focused = true, keyboard, systemClipboard = true, tabId, copyScope = tabId, onStatus, onFallback, desktop = false, zoom = 1 },
  ref,
) {
  const windowVisible = useWindowVisibility();
  const screenVisible = visible && windowVisible;
  const box = useRef(),
    rfb = useRef(),
    input = useRef(),
    current = useRef({ visible, keyboard, onStatus, onFallback }),
    displayResize = useRef();
  current.current = { visible: screenVisible && focused, keyboard, systemClipboard, tabId, onStatus, onFallback, zoom };
  const failures = useRef(0);
  const [connection, setConnection] = useState("connecting"),
    [attempt, setAttempt] = useState(0),
    [sizeError, setSizeError] = useState(false);
  const [warm, setWarm] = useState(false);
  const retain = retainWhileHidden && windowVisible && connection === "connected";
  const streamWanted = screenVisible || (retain && warm);
  useEffect(() => {
    if (!retain) { setWarm(false); return; }
    if (screenVisible) { setWarm(true); return; }
    const timeout = setTimeout(() => setWarm(false), 2000);
    return () => clearTimeout(timeout);
  }, [retain, screenVisible]);
  useEffect(() => {
    if (!screenVisible || !focused) input.current?.deactivate();
    if (rfb.current) rfb.current.viewOnly = !screenVisible;
  }, [screenVisible, focused]);
  useEffect(() => { displayResize.current?.update(); }, [zoom]);
  useEffect(() => { input.current?.cancelCopy(); }, [copyScope]);
  useImperativeHandle(ref, () => ({
    focus: () => screenVisible && rfb.current?.focus(),
    edit: (action) =>
      screenVisible && input.current?.focused()
        ? input.current?.edit(action)
        : false,
    copy: () => screenVisible && input.current?.copy(),
    receiveCopy: (value) => screenVisible && input.current?.receiveCopy(value),
    paste: () => screenVisible && input.current?.readAndPaste(),
    pasteText: (text) => Boolean(screenVisible && input.current?.paste(text)),
    transfer: () =>
      screenVisible && onFallback(input.current?.text() || "", "可在此使用本机复制、粘贴。"),
  }));
  useEffect(() => {
    if (!streamWanted) return;
    const container = box.current;
    if (!container) return;
    let disposed = false,
      client,
      sizing,
      keys,
      clearHandshake,
      reconnectTimer;
    setConnection("connecting");
    setSizeError(false);
    const retry = () => {
      if (disposed) return;
      setConnection("disconnected");
      clearTimeout(reconnectTimer);
      reconnectTimer = setTimeout(
        () => setAttempt((v) => v + 1),
        Math.min(1000 * 2 ** failures.current++, 5000),
      );
    };
    const desktopPrefix = desktop ? "/claude-desktop" : "";
    const credentials = new AbortController();
    const desktopChannel = desktop ? desktopInputChannel(
      () => new WebSocket(runtimeSocketURL("/claude-desktop/input")),
      { legacyRequest: value => api("/input", { target: "desktop", id: "desktop", ...value }, "POST", {}, { signal: credentials.signal }) },
    ) : null;
    api(`${desktopPrefix}/vnc-credentials`, undefined, "GET", {}, { signal: credentials.signal })
      .then(({ password, display_scale, dynamic_scale, pixel_wheel }) =>
        loadRFB().then(RFB => ({ password, display_scale, dynamic_scale, pixel_wheel, RFB })))
      .then(({ password, display_scale, dynamic_scale, pixel_wheel, RFB }) => {
        if (disposed) return;
        client = new RFB(
          container,
          runtimeSocketURL(`${desktopPrefix}/vnc`),
          {
            credentials: { password }, cageBrowserDisplay: !desktop,
            // The Linux browser scrolls its page by the distance of a trackpad
            // gesture. A menu or a second pane declines it and gets wheel steps.
            cageWheelSink: !desktop && pixel_wheel === true
              ? wheel => api("/browser/wheel", wheel).then(reply => reply?.handled === true)
              : undefined,
          },
        );
        clearHandshake = limitDisplayHandshake(client);
        rfb.current = client;
        // A Linux guest takes key events as sent; see guest-keys.mjs.
        keys = guestKeys(client.sendKey.bind(client));
        client.sendKey = keys.sendKey;
        client.scaleViewport = true;
        client.resizeSession = false;
        client.background = "var(--paper)";
        client.qualityLevel = 8;
        client.compressionLevel = 2;
        client.addEventListener("firstframe", () => {
          if (disposed) return;
          failures.current = 0;
          setConnection("connected");
        });
        client.addEventListener("connect", () => {
          if (disposed) return;
          setConnection("waiting");
          sizing = followDisplaySize({
            client, container, desktop, density: display_scale, follow: dynamic_scale === true,
            zoom: () => current.current.zoom,
            resize: (size) => api(desktop ? "/claude-desktop/resize" : "/browser/resize", size),
            onError: () => setSizeError(true),
            onSuccess: () => setSizeError(false),
          });
          displayResize.current = sizing;
          const desktopText = desktop && desktopTextInput(
            client, desktopChannel?.request,
            committed => !disposed && (committed || current.current.visible),
            () => window.cageSharedClipboardActive,
          );
          const preparePaste = () => {
            const id = current.current.tabId;
            return prepareClipboardPaste(desktop ? "desktop" : "browser", id, {
              valid: () => !disposed && current.current.visible && current.current.tabId === id,
            });
          };
          input.current = installRemoteInput({
            events: client,
            setKeyboardTarget: target => client.cageSetKeyboardTarget(target),
            sendKey: (...key) => client.sendKey(...key),
            focus: () => client.focus(),
            pasteText: text => {
              if (desktop || current.current.systemClipboard) return client.cagePasteText(text);
              const prepared = preparePaste();
              return client.cageRunInput(() => prepared.send({ text })).finally(() => prepared.dispose());
            },
            runKeyAction: action => client.cageRunInput(action),
          }, container, {
            systemClipboard: () => current.current.systemClipboard,
            claudeDesktop: desktop,
            copyText: !desktop
              ? (_sendCopy, valid, { id, context, key }) => {
                if (current.current.systemClipboard !== false) return undefined;
                if (!valid()) throw new Error("复制位置已切换，请重新复制");
                return api("/browser/" + (key === "x" ? "cut" : "copy"), { id, context });
              }
              : undefined,
            setCopyContext: desktop ? undefined : (context, valid) => client.cageRunInput(async () => {
              if (!valid()) return;
              try { await api("/browser/copy-context", { id: current.current.tabId, context }); }
              catch {
                if (valid()) {
                  input.current?.cancelCopy();
                  current.current.onStatus("复制按钮同步暂未就绪，可使用复制快捷键或文本传递");
                }
                // A metadata failure must not cancel the user's queued click.
              }
            }),
            preparePaste,
            pasteContent: (content, prepared) => {
              const id = current.current.tabId;
              const valid = () => !disposed && current.current.visible && current.current.tabId === id;
              return client.cagePasteContent(content,
                (payload) => {
                  if (!valid()) throw new Error("输入目标已切换，请重新粘贴图片");
                  return payload.files || payload.fileSelection
                    ? sendFiles(payload, desktop ? "desktop" : "browser", id, { valid })
                    : sendImage(payload, desktop ? "desktop" : "browser", id, { prepared });
                }, valid, !desktop && !current.current.systemClipboard ? text => prepared.send({ text }) : undefined);
            },
            insertText: desktop ? desktopText.insert : (text) => {
              const id = current.current.tabId;
              return client.cageRunInput(() => {
                if (disposed || !current.current.visible || current.current.tabId !== id)
                  throw new Error("输入位置已切换，请重新输入");
                return api("/browser/insert-text", { id, text });
              });
            },
            insertComposition: (id, value) => client.cageRunInput(async () => {
              if (value.mode !== "cancel" && (disposed || !current.current.visible ||
                  (desktop ? "desktop" : current.current.tabId) !== id))
                throw new Error("输入位置已切换，请重新输入");
              const result = desktop ? await desktopChannel.request(value)
                : await api("/input", { target: "browser", id, ...value });
              if (value.mode !== "cancel" && !result.available)
                throw new Error("输入位置已失去焦点，请重新输入");
              return result;
            }, value),
            tabId: () => desktop ? "desktop" : current.current.tabId,
            caretRect: async (session) => {
              const id = desktop ? "desktop" : current.current.tabId;
              const value = desktop ? await desktopText.status(session)
                : await api("/input", { target: "browser", id, mode: "status", session });
              return !disposed && current.current.visible &&
                (desktop ? "desktop" : current.current.tabId) === id ? value : null;
            },
            mode: () => current.current.keyboard,
            isActive: () => current.current.visible,
            onStatus: (t) => current.current.onStatus(t),
            onFallback: (...args) => current.current.onFallback(...args),
          });
          if (current.current.visible && !document.activeElement?.closest(".chrome")) client.focus();
        });
        client.addEventListener("disconnect", () => {
          desktopChannel?.dispose();
          keys?.stop();
          if (disposed) return;
          input.current?.dispose();
          input.current = null;
          sizing?.dispose();
          displayResize.current = null;
          retry();
        });
        client.addEventListener("securityfailure", () => {
          retry();
        });
      })
      .catch(() => {
        retry();
      });
    return () => {
      disposed = true;
      credentials.abort();
      desktopChannel?.dispose();
      sizing?.dispose();
      displayResize.current = null;
      clearTimeout(reconnectTimer);
      input.current?.dispose();
      input.current = null;
      keys?.stop();
      clearHandshake?.();
      client?.disconnect();
      rfb.current = null;
    };
  }, [attempt, streamWanted, desktop]);
  useEffect(() => {
    if (focused && screenVisible && connection === "connected") {
      const t = setTimeout(() => { if (!document.activeElement?.closest(".chrome")) rfb.current?.focus(); }, 80);
      return () => clearTimeout(t);
    }
  }, [focused, screenVisible, connection]);
  return (
    <div className={`remote-view ${visible ? "" : "concealed"}`}>
      <div className="remote-canvas" ref={box} />
      {sizeError && connection === "connected" && (
        <DisplaySizeWarning className="remote-size-warning connection-banner" onRetry={() => displayResize.current?.retry()} />
      )}
      {connection !== "connected" && (
        // Once an attempt has failed, retries (automatic or from the button)
        // only spin the icon: the title and button stay put instead of
        // swapping with "connecting" on every attempt.
        <div className="view-overlay">
          <RefreshCw className={connection !== "disconnected" ? "spin" : ""} />
          <h3>
            {connection !== "disconnected" && failures.current === 0 ? translate("正在连接画面") : translate("画面连接已断开")}
          </h3>
          <p>{translate("后台任务不会因画面断开而自动结束。")}</p>
          {(connection !== "connecting" || failures.current > 0) && (
            <button
              className="primary"
              onClick={() => setAttempt((v) => v + 1)}
            >
              {translate("重新连接画面")}
            </button>
          )}
        </div>
      )}
    </div>
  );
});

export { Modal } from "./modal";
