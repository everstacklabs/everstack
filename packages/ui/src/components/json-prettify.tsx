import { JsonEditor, githubDarkTheme } from 'json-edit-react'
import type { CSSProperties } from 'react'

export const JsonPrettify = ({ json }: { json: any }) => {
    const containerBase: CSSProperties =
        typeof githubDarkTheme.styles?.container === 'object' && !Array.isArray(githubDarkTheme.styles?.container)
            ? (githubDarkTheme.styles.container as CSSProperties)
            : {}
    return (
        <div className="max-w-full max-h-full overflow-auto">
            <JsonEditor
                data={json}
                theme={{
                    ...githubDarkTheme,
                    styles: {
                        ...githubDarkTheme.styles,
                        container: {
                            ...containerBase,
                            fontSize: '12px',
                            width: '100%',
                            whiteSpace: 'nowrap',
                            wordBreak: "unset",
                            overflowWrap: "unset",
                        },
                    },
                }}
                collapse={true}
                className='w-full h-full'
            />
        </div>
    );
};