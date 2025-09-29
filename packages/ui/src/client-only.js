"use strict";
Object.defineProperty(exports, "__esModule", { value: true });
exports.ClientOnly = void 0;
var framer_motion_1 = require("framer-motion");
var react_1 = require("react");
var ClientOnly = function (_a) {
    var children = _a.children, fallback = _a.fallback, _b = _a.fadeInDuration, fadeInDuration = _b === void 0 ? 0.5 : _b, className = _a.className;
    var _c = (0, react_1.useState)(false), clientReady = _c[0], setClientReady = _c[1];
    (0, react_1.useEffect)(function () {
        setClientReady(true);
    }, []);
    var Comp = fadeInDuration ? framer_motion_1.motion.div : "div";
    return (<framer_motion_1.AnimatePresence>
            {clientReady ? (<Comp {...(fadeInDuration
            ? {
                initial: { opacity: 0 },
                animate: { opacity: 1 },
                transition: { duration: fadeInDuration },
            }
            : {})} className={className}>
                    {children}
                </Comp>) : (fallback || null)}
        </framer_motion_1.AnimatePresence>);
};
exports.ClientOnly = ClientOnly;
