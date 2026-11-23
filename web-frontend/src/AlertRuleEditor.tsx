import { defaultKeymap, history, historyKeymap } from '@codemirror/commands'
import { HighlightStyle, StreamLanguage, syntaxHighlighting, type StringStream } from '@codemirror/language'
import { Annotation, Compartment, EditorState, Transaction } from '@codemirror/state'
import { EditorView, keymap, lineNumbers } from '@codemirror/view'
import { tags } from '@lezer/highlight'
import { useEffect, useRef, useState } from 'react'

type GruleState = { quote: '"' | "'" | null; blockComment: boolean }

function readString(stream: StringStream, state: GruleState) {
  const quote = state.quote!
  while (!stream.eol()) {
    const char = stream.next()
    if (char === '\\') stream.next()
    else if (char === quote && !stream.eat(quote)) {
      state.quote = null
      break
    }
  }
  return 'string'
}

function readBlockComment(stream: StringStream, state: GruleState) {
  state.blockComment = !stream.match(/^.*?\*\//)
  if (state.blockComment) stream.skipToEnd()
  return 'comment'
}

const grule = StreamLanguage.define<GruleState>({
  name: 'grule',
  startState: () => ({ quote: null, blockComment: false }),
  token(stream, state) {
    if (state.blockComment) return readBlockComment(stream, state)
    if (state.quote) return readString(stream, state)
    if (stream.eatSpace()) return null
    if (stream.match('//')) {
      stream.skipToEnd()
      return 'comment'
    }
    if (stream.match('/*')) return readBlockComment(stream, state)
    const next = stream.peek()
    if (next === '"' || next === "'") {
      state.quote = next
      stream.next()
      return readString(stream, state)
    }
    if (stream.match(/^(?:0x(?:[0-9a-f]+(?:\.[0-9a-f]*)?|\.[0-9a-f]+)p[+-]?\d+|0x[0-9a-f]+|(?:\d+\.\d+|\.\d+|\d+)(?:e[+-]?\d+)?)/i)) return 'number'
    if (stream.match(/^[a-z][a-z0-9]*/i)) {
      const name = stream.current()
      if (/^(rule|salience|when|then)$/i.test(name)) return 'keyword'
      if (/^(true|false|nil)$/i.test(name)) return 'atom'
      if (stream.match(/^\s*\(/, false)) return 'functionName'
      return stream.string.charAt(stream.start - 1) === '.' ? 'propertyName' : 'variableName'
    }
    if (stream.match(/^(?:&&|\|\||[<>=!+*/-]=?|[%&|])/)) return 'operator'
    stream.next()
    return null
  },
  tokenTable: { functionName: tags.function(tags.variableName), atom: tags.atom },
})

const highlighting = syntaxHighlighting(HighlightStyle.define([
  { tag: tags.keyword, class: 'grule-keyword' },
  { tag: [tags.number, tags.atom], class: 'grule-literal' },
  { tag: tags.string, class: 'grule-string' },
  { tag: tags.comment, class: 'grule-comment' },
  { tag: tags.propertyName, class: 'grule-property' },
  { tag: tags.function(tags.variableName), class: 'grule-function' },
  { tag: tags.operator, class: 'grule-operator' },
]))

const loadDocument = Annotation.define<boolean>()
const maxRuleLength = 32768

function editingMode(disabled: boolean) {
  return [
    EditorState.readOnly.of(disabled),
    EditorView.editable.of(!disabled),
    EditorView.contentAttributes.of({
      tabindex: disabled ? '-1' : '0',
      'aria-disabled': String(disabled),
    }),
  ]
}

export function AlertRuleEditor({ value, disabled, labelId, onChange }: {
  value: string
  disabled: boolean
  labelId: string
  onChange: (value: string) => void
}) {
  const host = useRef<HTMLDivElement>(null)
  const editor = useRef<EditorView | null>(null)
  const change = useRef(onChange)
  const [mode] = useState(() => new Compartment())

  useEffect(() => { change.current = onChange }, [onChange])

  useEffect(() => {
    const parent = host.current
    if (!parent) return
    const view = new EditorView({
      parent,
      extensions: [
        grule, highlighting, lineNumbers(), history(),
        keymap.of([...defaultKeymap, ...historyKeymap]),
        EditorView.lineWrapping,
        EditorView.contentAttributes.of({
          'aria-labelledby': labelId,
          'aria-required': 'true',
          spellcheck: 'false',
          autocapitalize: 'off',
          autocorrect: 'off',
        }),
        mode.of(editingMode(true)),
        EditorState.changeFilter.of(transaction => !transaction.docChanged
          || transaction.annotation(loadDocument) === true
          || transaction.newDoc.length <= maxRuleLength),
        EditorView.updateListener.of(update => {
          if (update.docChanged && !update.transactions.some(transaction => transaction.annotation(loadDocument))) {
            change.current(update.state.doc.toString())
          }
        }),
      ],
    })
    editor.current = view
    return () => {
      editor.current = null
      view.destroy()
    }
  }, [labelId, mode])

  useEffect(() => {
    const view = editor.current
    if (view && view.state.doc.toString() !== value) {
      view.dispatch({
        changes: { from: 0, to: view.state.doc.length, insert: value },
        annotations: [loadDocument.of(true), Transaction.addToHistory.of(false)],
      })
    }
  }, [labelId, value])

  useEffect(() => {
    editor.current?.dispatch({ effects: mode.reconfigure(editingMode(disabled)) })
  }, [disabled, labelId, mode])

  return <div className="alert-rule-editor" ref={host} />
}
