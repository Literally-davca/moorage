<script lang="ts">
  import { untrack } from 'svelte';
  import { Compartment, EditorState } from '@codemirror/state';
  import { EditorView, keymap, lineNumbers, highlightActiveLine, highlightActiveLineGutter, drawSelection } from '@codemirror/view';
  import { defaultKeymap, history, historyKeymap, indentWithTab } from '@codemirror/commands';
  import { HighlightStyle, syntaxHighlighting, indentOnInput, bracketMatching } from '@codemirror/language';
  import { yaml } from '@codemirror/lang-yaml';
  import { tags as t } from '@lezer/highlight';
  import { autoIndentCompose as indentCompose, needsComposeIndent } from './composeIndent';

  let {
    value = $bindable(''),
    language = 'yaml',
    readonly = false,
    label,
    minHeight = 320,
    autoIndentCompose = false,
    onAutoIndent,
  }: {
    value: string;
    language?: 'yaml' | 'plain';
    readonly?: boolean;
    label: string;
    minHeight?: number;
    autoIndentCompose?: boolean;
    onAutoIndent?: () => void;
  } = $props();

  let host: HTMLDivElement;
  let view: EditorView | undefined;
  // readonly can flip after mount (role/host change): reconfigure, don't
  // keep the mount-time value.
  const readOnlyComp = new Compartment();

  // Colours come from the Moorage tokens so the editor follows the theme.
  const theme = EditorView.theme({
    '&': { backgroundColor: 'var(--well)', color: 'var(--foam)', borderRadius: 'var(--r-card)', fontSize: '13px' },
    '&.cm-focused': { outline: 'none', boxShadow: '0 0 0 2px var(--primary), 0 0 0 5px var(--primary-wash)' },
    '.cm-scroller': { fontFamily: 'var(--mono)', lineHeight: '1.65', padding: '8px 0' },
    '.cm-gutters': { backgroundColor: 'transparent', color: 'var(--murk)', border: 'none', paddingLeft: '6px' },
    '.cm-activeLine': { backgroundColor: 'var(--rope)' },
    '.cm-activeLineGutter': { backgroundColor: 'transparent', color: 'var(--mist)' },
    '.cm-cursor': { borderLeftColor: 'var(--primary)', borderLeftWidth: '2px' },
    '.cm-selectionBackground, &.cm-focused .cm-selectionBackground': { backgroundColor: 'var(--primary-wash) !important' },
    '.cm-content': { caretColor: 'var(--primary)' },
  });

  const highlight = HighlightStyle.define([
    { tag: [t.propertyName, t.definition(t.propertyName)], color: 'var(--foam)', fontWeight: '500' },
    { tag: [t.string, t.special(t.string)], color: 'var(--afloat-text)' },
    { tag: [t.number, t.bool, t.null], color: 'var(--primary-text)' },
    { tag: [t.comment, t.lineComment], color: 'var(--murk)', fontStyle: 'italic' },
    { tag: [t.punctuation, t.separator, t.squareBracket, t.brace], color: 'var(--haze)' },
    { tag: [t.meta, t.labelName, t.typeName], color: 'var(--signal-text)' },
  ]);

  // Created once; later value changes are applied by the effect below, never by re-creating the editor.
  $effect(() => {
    const initial = untrack(() => value);
    const ro = untrack(() => readonly);
    view = new EditorView({
      parent: host,
      state: EditorState.create({
        doc: initial,
        extensions: [
          lineNumbers(),
          highlightActiveLineGutter(),
          highlightActiveLine(),
          drawSelection(),
          history(),
          indentOnInput(),
          bracketMatching(),
          keymap.of([indentWithTab, ...defaultKeymap, ...historyKeymap]),
          language === 'yaml' ? yaml() : [],
          syntaxHighlighting(highlight),
          theme,
          EditorState.tabSize.of(2),
          readOnlyComp.of(EditorState.readOnly.of(ro)),
          EditorView.contentAttributes.of({ 'aria-label': label }),
          EditorView.updateListener.of((u) => {
            if (u.docChanged) value = u.state.doc.toString();
          }),
          EditorView.domEventHandlers({
            paste(event, ed) {
              if (!autoIndentCompose || ed.state.facet(EditorState.readOnly) || language !== 'yaml') return false;
              const text = event.clipboardData?.getData('text/plain');
              if (!text || !needsComposeIndent(text)) return false;
              const sel = ed.state.selection.main;
              const existingEmpty = ed.state.doc.toString().trim() === '' || (sel.from === 0 && sel.to === ed.state.doc.length);
              // Only reconstruct whole-snippet compose indentation when pasting a multi-line compose block
              // at root column 0 (replacing doc or pasting into an empty line at indent 0).
              const lineStart = ed.state.doc.lineAt(sel.from);
              const atLineColZero = sel.from === lineStart.from && lineStart.text.trim() === '';
              if (!existingEmpty && !atLineColZero) return false;
              const res = indentCompose(text);
              if (!res.changed) return false;
              event.preventDefault();
              ed.dispatch({
                changes: { from: sel.from, to: sel.to, insert: res.text },
                selection: { anchor: sel.from + res.text.length },
                userEvent: 'input.paste',
              });
              onAutoIndent?.();
              return true;
            },
          }),
        ],
      }),
    });
    return () => view?.destroy();
  });

  export function undo() {
    if (!view) return;
    import('@codemirror/commands').then((m) => m.undo(view!));
  }

  $effect(() => {
    const ro = readonly;
    if (view && view.state.facet(EditorState.readOnly) !== ro) {
      view.dispatch({ effects: readOnlyComp.reconfigure(EditorState.readOnly.of(ro)) });
    }
  });

  // external value changes (reload, convert) replace the document
  $effect(() => {
    const v = value;
    if (view && v !== view.state.doc.toString()) {
      view.dispatch({ changes: { from: 0, to: view.state.doc.length, insert: v } });
    }
  });
</script>

<div class="editor" bind:this={host} style="--min:{minHeight}px"></div>

<style>
  .editor {
    min-width: 0;
  }
  .editor :global(.cm-editor) {
    max-width: 100%;
    min-height: var(--min);
    box-shadow: inset 0 0 0 1px var(--rope);
  }
  .editor :global(.cm-scroller) {
    min-height: var(--min);
  }
</style>
