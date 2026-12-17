// Copyright 2026 The Kubeflow Authors
// SPDX-License-Identifier: Apache-2.0
// Benchmark only. Sample glibc across arenas, trim only on explicit request.
#include <malloc.h>
#include <node_api.h>

static napi_value measure(napi_env env, napi_callback_info info) {
    napi_value flag, output, value;
    size_t argc = 1;
    bool trim = false;
    napi_get_cb_info(env, info, &argc, &flag, NULL, NULL);
    if (argc) napi_get_value_bool(env, flag, &trim);
    if (trim) malloc_trim(0);
    struct mallinfo2 m = mallinfo2();
    napi_create_object(env, &output);
    napi_create_double(env, m.uordblks, &value);
    napi_set_named_property(env, output, "allocated", value);
    napi_create_double(env, m.fordblks, &value);
    napi_set_named_property(env, output, "free", value);
    napi_create_double(env, m.hblkhd, &value);
    napi_set_named_property(env, output, "mapped", value);
    return output;
}

NAPI_MODULE_INIT() {
    napi_value fn;
    napi_create_function(env, "measure", NAPI_AUTO_LENGTH, measure, NULL, &fn);
    return fn;
}
