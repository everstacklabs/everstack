declare module 'json-edit-react' {
    import * as React from 'react';
    export const githubDarkTheme: Record<string, unknown>;
    export interface JsonEditorProps {
        json: unknown;
        onChange?: (json: unknown) => void;
        className?: string;
    }
    export const JsonEditor: React.FC<JsonEditorProps>;
}
