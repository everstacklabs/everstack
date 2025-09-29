"use strict";
Object.defineProperty(exports, "__esModule", { value: true });
exports.Counter = exports.Header = exports.setupCounter = void 0;
// utils
var counter_1 = require("./utils/counter");
Object.defineProperty(exports, "setupCounter", { enumerable: true, get: function () { return counter_1.setupCounter; } });
// components
var header_1 = require("./components/header");
Object.defineProperty(exports, "Header", { enumerable: true, get: function () { return header_1.Header; } });
var counter_2 = require("./components/counter");
Object.defineProperty(exports, "Counter", { enumerable: true, get: function () { return counter_2.Counter; } });
