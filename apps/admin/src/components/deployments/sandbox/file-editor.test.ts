import { describe, expect, it } from 'vitest'
import { languageFor } from './file-editor'

describe('languageFor', () => {
    it('uses the extension when there is one', () => {
        expect(languageFor('/workspace/app/main.tsx')).toBe('typescript')
        expect(languageFor('/workspace/run.sh')).toBe('shell')
        expect(languageFor('/workspace/Dockerfile')).toBe('dockerfile')
    })

    it('colours extensionless scripts in shell folders', () => {
        expect(languageFor('/etc/bash_completion.d/git-prompt', '# In git versions < 1.7.12')).toBe('shell')
        expect(languageFor('/etc/profile.d/01-locale-fix')).toBe('shell')
    })

    it('reads the interpreter from a #! line', () => {
        expect(languageFor('/usr/local/bin/tool', '#!/usr/bin/env bash\necho hi')).toBe('shell')
        expect(languageFor('/usr/local/bin/tool', '#!/bin/sh\n')).toBe('shell')
        expect(languageFor('/usr/bin/pip', '#!/usr/bin/python3.12\nimport sys')).toBe('python')
        expect(languageFor('/workspace/cli', '#!/usr/bin/env node\n')).toBe('javascript')
    })

    it('knows shell dotfiles and leaves unknown files plain', () => {
        expect(languageFor('/root/.bash_profile')).toBe('shell')
        expect(languageFor('/root/.gitconfig')).toBe('ini')
        expect(languageFor('/etc/hostname', 'sandbox')).toBe('plaintext')
        expect(languageFor('/usr/bin/ssh-wrapper', '#!/opt/ssh-thing\n')).toBe('plaintext')
    })
})

describe('languageFor, more Linux files', () => {
    it('covers system rc files, Ruby build files and BOM shebangs', () => {
        expect(languageFor('/etc/bash.bashrc')).toBe('shell')
        expect(languageFor('/etc/zsh/zshrc')).toBe('shell')
        expect(languageFor('/etc/bash_completion')).toBe('shell')
        expect(languageFor('/workspace/.envrc')).toBe('shell')
        expect(languageFor('/workspace/Gemfile')).toBe('ruby')
        expect(languageFor('/usr/bin/x', '﻿#!/bin/bash\n')).toBe('shell')
        expect(languageFor('/usr/bin/x', '#!/usr/bin/env nodejs\n')).toBe('javascript')
    })
})
