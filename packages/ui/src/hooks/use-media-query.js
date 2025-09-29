"use strict";
Object.defineProperty(exports, "__esModule", { value: true });
exports.useMediaQuery = useMediaQuery;
var react_1 = require("react");
function getDevice() {
    if (typeof window === "undefined")
        return null;
    return window.matchMedia("(min-width: 1024px)").matches
        ? "desktop"
        : window.matchMedia("(min-width: 640px)").matches
            ? "tablet"
            : "mobile";
}
function getDimensions() {
    if (typeof window === "undefined")
        return null;
    return { width: window.innerWidth, height: window.innerHeight };
}
function useMediaQuery() {
    var _a = (0, react_1.useState)(getDevice()), device = _a[0], setDevice = _a[1];
    var _b = (0, react_1.useState)(getDimensions()), dimensions = _b[0], setDimensions = _b[1];
    (0, react_1.useEffect)(function () {
        var checkDevice = function () {
            setDevice(getDevice());
            setDimensions(getDimensions());
        };
        // Initial detection
        checkDevice();
        // Listener for windows resize
        window.addEventListener("resize", checkDevice);
        // Cleanup listener
        return function () {
            window.removeEventListener("resize", checkDevice);
        };
    }, []);
    return {
        device: device,
        width: dimensions === null || dimensions === void 0 ? void 0 : dimensions.width,
        height: dimensions === null || dimensions === void 0 ? void 0 : dimensions.height,
        isMobile: device === "mobile",
        isTablet: device === "tablet",
        isDesktop: device === "desktop",
    };
}
