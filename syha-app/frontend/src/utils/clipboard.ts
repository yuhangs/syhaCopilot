// Clipboard utility — enables right-click copy/paste across the application.
// Registers a global context menu handler that works on any text-containing element.

let initialized = false;

export function initClipboard(): void {
  if (initialized || typeof document === 'undefined') return;
  initialized = true;

  document.addEventListener('contextmenu', handleContextMenu);
  document.addEventListener('copy', handleCopy);
  document.addEventListener('paste', handlePaste);
  document.addEventListener('cut', handleCut);
}

function handleContextMenu(e: MouseEvent) {
  const target = e.target as HTMLElement;
  const selection = window.getSelection();

  // If there's a selection, show the native menu (Copy/Paste/Select All)
  if (selection && selection.toString().length > 0) {
    // Don't prevent default — let the native context menu show
    return;
  }

  // If clicking on a text input or textarea, let native behavior work
  if (target.tagName === 'INPUT' || target.tagName === 'TEXTAREA') {
    return;
  }

  // For non-editable content, still allow native context menu
  // (browsers/WebView2 handle copy automatically for selected text)
}

function handleCopy(e: ClipboardEvent) {
  const selection = window.getSelection();
  if (!selection || selection.toString().length === 0) return;

  // Format the copied text — strip excessive whitespace from code blocks
  let text = selection.toString();
  if (text.length > 0 && selection.rangeCount > 0) {
    // Keep the raw text as-is; the native copy handler works fine
    e.clipboardData?.setData('text/plain', text);
    e.preventDefault();
  }
}

function handlePaste(e: ClipboardEvent) {
  const target = e.target as HTMLElement;
  // Only handle paste on inputs and textareas
  if (target.tagName !== 'INPUT' && target.tagName !== 'TEXTAREA') {
    return;
  }
  // Native paste handling is sufficient — let it proceed
}

function handleCut(e: ClipboardEvent) {
  const target = e.target as HTMLElement;
  if (target.tagName !== 'INPUT' && target.tagName !== 'TEXTAREA') {
    return;
  }
  // Native cut handling is sufficient
}

// Programmatic copy — can be called from buttons/code blocks
export async function copyToClipboard(text: string): Promise<boolean> {
  try {
    await navigator.clipboard.writeText(text);
    return true;
  } catch {
    // Fallback for older browsers/WebView
    try {
      const textarea = document.createElement('textarea');
      textarea.value = text;
      textarea.style.position = 'fixed';
      textarea.style.opacity = '0';
      document.body.appendChild(textarea);
      textarea.select();
      document.execCommand('copy');
      document.body.removeChild(textarea);
      return true;
    } catch {
      return false;
    }
  }
}

// Programmatic paste — reads clipboard text
export async function pasteFromClipboard(): Promise<string> {
  try {
    return await navigator.clipboard.readText();
  } catch {
    return '';
  }
}
