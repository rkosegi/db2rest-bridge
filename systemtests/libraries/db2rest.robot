# Copyright 2026 Richard Kosegi
#
# Licensed under the Apache License, Version 2.0 (the "License");
# you may not use this file except in compliance with the License.
# You may obtain a copy of the License at
#
#     http://www.apache.org/licenses/LICENSE-2.0
#
# Unless required by applicable law or agreed to in writing, software
# distributed under the License is distributed on an "AS IS" BASIS,
# WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
# See the License for the specific language governing permissions and
# limitations under the License.

*** Settings ***
Library    OperatingSystem
Library    String
Library    yaml
Library    Collections
Library    JSONLibrary
Library    RequestsLibrary

*** Keywords ***
Init Session
    [Documentation]     Create requests session
    ${headers}          Create Dictionary   Accept=application/json     Content-Type=application/json
    ${session}          RequestsLibrary.Create Session   client     http://127.0.0.1:22001/api/v1   headers=${headers}
    ${raw_session}      RequestsLibrary.Create Session   raw        http://127.0.0.1:22001
    RETURN              ${session}

Wait For Server
    [Documentation]     Check server version. This waits until server is available for 10 seconds at most
    Builtin.Log         Checking server version
    ${text}             Builtin.Wait Until Keyword Succeeds     10   1 sec   db2rest.Get Server Health
    Builtin.Log         ${text}


Make DSN
    [Documentation]     Builds a DSN from args
    [Arguments]         ${user}    ${pass}     ${host}   ${db}
    ${result}           String.Format String    {}:{}@tcp({})/{}?parseTime=true     ${user}     ${pass}     ${host}     ${db}
    RETURN              ${result}

Create Config
    [Documentation]     Creates base configuration object for backend
    [Arguments]         ${backend}  ${dsn}
    ${logging}          Builtin.Create Dictionary   level=debug
    ${backendObj}       Builtin.Create Dictionary   create=${True}  read=${True}  update=${True}  delete=${True}  dsn=${dsn}
    ${backends}         Builtin.Create Dictionary   ${backend}=${backendObj}
    ${telemetry}        Builtin.Create Dictionary   enabled=${True}     path=/metrics
    ${server}           Builtin.Create Dictionary   telemetry=${telemetry}
    ${result}           Builtin.Create Dictionary   logging=${logging}      backends=${backends}    server=${server}
    RETURN              ${result}

Write To Yaml
    [Documentation]     Writes object to the YAML file
    [Arguments]         ${path}     ${dict}
    ${str}              Evaluate    yaml.safe_dump(${dict}, default_flow_style=False)    modules=yaml
    OperatingSystem.Create File     ${path}    ${str}

Merge Recursive
    [Documentation]     Merges 2 dictionaries recursively
    [Arguments]         ${d1}    ${d2}
    &{result}           Collections.Copy Dictionary    ${d1}

    FOR    ${key}    IN    @{d2.keys()}
        ${key_exists}=    Run Keyword And Return Status    Dictionary Should Contain Key    ${result}    ${key}
        IF    ${key_exists}
            ${is_dict1}=    Builtin.Evaluate    isinstance($result.get($key), dict)
            ${is_dict2}=    Builtin.Evaluate    isinstance($d2.get($key), dict)
            IF    ${is_dict1} and ${is_dict2}
                ${nested_merged}=    Merge Recursive    ${result['${key}']}    ${d2['${key}']}
                Collections.Set To Dictionary    ${result}    ${key}=${nested_merged}
            ELSE
                Collections.Set To Dictionary    ${result}    ${key}=${d2['${key}']}
            END
        ELSE
            Collections.Set To Dictionary    ${result}    ${key}=${d2['${key}']}
        END
    END
    RETURN    ${result}

List Configured Backends
    ${response}         REST Get        /backends
    RequestsLibrary.Status Should Be    200    ${response}
    RETURN              ${response.json()}

Get Server Version
    [Documentation]     Retrieve server version
    ${response}         REST Get        /version
    RequestsLibrary.Status Should Be    200    ${response}
    RETURN              ${response.json()}

Get Server Health
    [Documentation]     Retrieve server health
    ${response}         RequestsLibrary.Get On Session    alias=raw    url=/health
    RequestsLibrary.Status Should Be    200    ${response}
    ${text}             String.Strip String     ${response.text}
    Builtin.Should be equal      ${text}   OK
    RETURN              ${response.text}

Run Server
    [Documentation]         Run server
    [Arguments]             ${logs}=logs    ${cov}=coverage
    Builtin.Log             Starting server ${SUITE_ID}
    Process.Start Process   ./dist/db2rest-cov server --log-level debug --config ${APP_CONFIG}
    ...                     cwd=.    alias=Server   shell=True
    ...                     stdout=${logs}/app-${SUITE_ID}.log
    ...                     stderr=${logs}/app-${SUITE_ID}.err
    ...                     env:GOCOVERDIR=${cov}

Run CLI
    [Documentation]     Run a CLI
    [Arguments]         ${id}   ${args}
    Builtin.Log         Running CLI with args ${args}
    ${needConfig}       Evaluate    $args.startswith('client')
    IF  ${needConfig}
        ${args}     Builtin.Catenate    --config ${APP_CONFIG}      ${args}
    END
    ${result}           Process.Run Process     ./dist/db2rest-cov ${args}
    ...                 cwd=.    alias=${id}   shell=True
    ...                 stdout=.cache/systemtests/${SUITE_ID}-${id}.log
    ...                 stderr=.cache/systemtests/${SUITE_ID}-${id}.err
    ...                 env:GOCOVERDIR=.cache/cov/it
    ${stdout}           OperatingSystem.Get File    .cache/systemtests/${SUITE_ID}-${id}.log
    Builtin.Log         ${stdout}
    ${stderr}           OperatingSystem.Get File    .cache/systemtests/${SUITE_ID}-${id}.err
    Builtin.Log         ${stderr}
    RETURN              ${result}

Run CLI With Arguments
    [Documentation]     Run a CLI client command with given arguments and return its standard output.
    ...    Process is started without shell, so arguments are passed verbatim, regardless of characters they contain.
    [Arguments]         ${id}    @{args}    ${rc}=0
    ${result}           Process.Run Process     ./dist/db2rest-cov    client    --config    ${APP_CONFIG}    @{args}
    ...                 cwd=.    alias=${id}
    ...                 stdout=.cache/systemtests/${SUITE_ID}-${id}.log
    ...                 stderr=.cache/systemtests/${SUITE_ID}-${id}.err
    ...                 env:GOCOVERDIR=.cache/cov/it
    Builtin.Log         ${result.stdout}
    Builtin.Log         ${result.stderr}
    Builtin.Should Be Equal    ${result.rc}    ${rc}    type=int
    RETURN              ${result.stdout}

Run CLI And Expect Success
    [Documentation]     Run a CLI and expect exit code to be 0
    [Arguments]         ${id}   ${args}
    ${result}           Run CLI     ${id}   ${args}
    Builtin.Should Be Equal    ${result.rc}    0    type=int

Item URI
    [Documentation]     Builds URI of single item. ID is URL-encoded as single path segment,
    ...    so it can contain any character, including '/'.
    [Arguments]         ${backend}    ${entity}    ${id}
    ${encoded}          Builtin.Evaluate    urllib.parse.quote(str($id), safe='')    modules=urllib.parse
    RETURN              /${backend}/${entity}/${encoded}

Create Item
    [Documentation]     Create single item in backend
    [Arguments]         ${backend}     ${entity}   ${body}
    ${response}         Create Item And Expect Status    ${backend}    ${entity}   ${body}    201
    RETURN              ${response.json()}

Create Item And Expect Status
    [Documentation]     Create single item in backend
    [Arguments]         ${backend}     ${entity}   ${body}    ${status}
    ${uri}              String.Format String    /{}/{}  ${backend}  ${entity}
    ${response}         REST Post       ${uri}  ${body}
    RequestsLibrary.Status Should Be    ${status}    ${response}
    RETURN              ${response}

Bulk Operation
    [Documentation]     Create/Update/Delete multiple items at once
    [Arguments]         ${backend}     ${entity}   ${mode}  ${items}
    ${uri}              String.Format String    /{}/{}/bulk  ${backend}  ${entity}
    &{obj}              Builtin.Create Dictionary   mode=${mode}      objects=${items}
    ${response}         REST Post       ${uri}  ${obj}
    RequestsLibrary.Status Should Be    200    ${response}
    RETURN              ${response}

Mutate
    [Documentation]     Perform mutate operation over entity.
    ...    Caller should check response to verify result of the operation.
    [Arguments]         ${backend}    ${entity}    ${mode}    ${filter}    ${body}=${null}
    ${uri}              String.Format String    /{}/{}/mutate  ${backend}  ${entity}
    &{obj}              Builtin.Create Dictionary   mode=${mode}      filter=${filter}    object=${body}
    ${response}         REST Post       ${uri}  ${obj}
    RETURN              ${response}

Delete Items With Predicate
    [Documentation]     Delete items that match given predicate
    [Arguments]         ${backend}      ${entity}   ${key}  ${value}    ${op}==
    &{filter}           Builtin.Create Dictionary   name=${key}     val=${value}    op=${op}
    &{filter}           Builtin.Create Dictionary   simple=${filter}
    ${response}         Mutate    ${backend}    ${entity}     DELETE     ${filter}
    RequestsLibrary.Status Should Be    204    ${response}

Update Items With Predicate
    [Documentation]     Update items that match given predicate
    [Arguments]         ${backend}      ${entity}   ${body}    ${key}  ${value}    ${op}==
    &{filter}           Builtin.Create Dictionary   name=${key}     val=${value}    op=${op}
    &{filter}           Builtin.Create Dictionary   simple=${filter}
    ${response}         Mutate    ${backend}    ${entity}     UPDATE     ${filter}    ${body}
    RequestsLibrary.Status Should Be    204    ${response}

List Items With Predicate
    [Documentation]     List all items that matches simple predicate (key OP value)
    [Arguments]         ${backend}      ${entity}   ${key}  ${value}    ${op}==    ${offset}=0    ${size}=20
    &{filter}           Builtin.Create Dictionary   name=${key}     val=${value}    op=${op}
    &{filter}           Builtin.Create Dictionary   simple=${filter}
    ${filterStr}        Convert Json To String    ${filter}
    ${uri}              String.Format String    /{}/{}    ${backend}  ${entity}
    &{params}           Builtin.Create Dictionary    page-offset=${offset}    page-size=${size}    filter=${filterStr}
    ${response}         REST Get    ${uri}    ${params}
    RequestsLibrary.Status Should Be    200    ${response}
    RETURN              ${response.json()}

Count Items With Predicate
    [Documentation]     Count items that matches simple predicate (key OP value)
    [Arguments]         ${backend}      ${entity}   ${key}  ${value}    ${op}==
    ${result}           List Items With Predicate    ${backend}    ${entity}    ${key}    ${value}    ${op}
    RETURN              ${result}[total_count]

Execute Transaction Template
    [Documentation]     Execute transaction template from server configuration and check response status
    [Arguments]         ${backend}    ${name}    ${vars}    ${status}=200
    ${uri}              String.Format String    /{}/_transaction/{}    ${backend}    ${name}
    ${response}         REST Post    ${uri}    ${vars}
    RequestsLibrary.Status Should Be    ${status}    ${response}
    RETURN              ${response}

Execute Transaction
    [Documentation]     Execute arbitrary transaction defined by caller and check response status
    [Arguments]         ${backend}    ${tx}    ${status}=200
    ${uri}              String.Format String    /{}/_transaction    ${backend}
    ${response}         REST Post    ${uri}    ${tx}
    RequestsLibrary.Status Should Be    ${status}    ${response}
    RETURN              ${response}

List Simple
    [Documentation]     List items without further restrictions
    [Arguments]         ${backend}      ${entity}
    ${uri}              String.Format String    /{}/{}    ${backend}  ${entity}
    ${response}         REST Get    ${uri}
    RequestsLibrary.Status Should Be    200    ${response}
    RETURN              ${response.json()}

List Entities
    [Documentation]     List existing entities in the backend
    [Arguments]         ${backend}
    ${uri}              String.Format String    /{}/_entities/    ${backend}
    ${response}         REST Get    ${uri}
    RequestsLibrary.Status Should Be    200    ${response}
    RETURN              ${response.json()}

Get Item By Id
    [Documentation]     Retrieves item by ID
    [Arguments]         ${backend}    ${entity}    ${id}
    ${uri}              Item URI    ${backend}  ${entity}    ${id}
    ${response}         REST Get    ${uri}
    RequestsLibrary.Status Should Be    200    ${response}
    RETURN              ${response.json()}

Exist Item By Id
    [Documentation]     Check if item exists by ID
    [Arguments]         ${backend}    ${entity}    ${id}
    ${uri}              Item URI    ${backend}  ${entity}    ${id}
    ${response}         REST Head    ${uri}
    RequestsLibrary.Status Should Be    204    ${response}
    RETURN              ${response}

Update Item By Id
    [Documentation]     Update item by ID
    [Arguments]         ${backend}    ${entity}    ${id}    ${body}
    ${uri}              Item URI    ${backend}  ${entity}    ${id}
    ${response}         REST Put    ${uri}    ${body}
    RequestsLibrary.Status Should Be    202    ${response}
    RETURN              ${response.json()}

Delete Item By Id
    [Documentation]     Delete item by ID
    [Arguments]         ${backend}    ${entity}    ${id}
    ${response}         Delete Item And Expect Status    ${backend}  ${entity}    ${id}    204
    RETURN              ${response}

Delete Item And Expect Status
    [Documentation]     Delete item by ID and expect status
    [Arguments]         ${backend}    ${entity}    ${id}    ${status}
    ${uri}              Item URI    ${backend}  ${entity}    ${id}
    ${response}         REST Delete    ${uri}
    RequestsLibrary.Status Should Be    ${status}    ${response}
    RETURN              ${response}

REST Get
    [Documentation]     Make a GET call and return response as a dictionary.
    ...    Query parameters are URL-encoded by library.
    [Arguments]         ${uri}    ${params}=${None}
    ${result}           RequestsLibrary.Get On Session    alias=client    url=${uri}    params=${params}
    RETURN              ${result}

REST Head
    [Documentation]     Make a HEAD call and return response as a dictionary
    [Arguments]         ${uri}
    ${result}           RequestsLibrary.Head On Session    alias=client    url=${uri}
    RETURN              ${result}

REST Post
    [Documentation]     Make a POST call and return response as a dictionary
    [Arguments]         ${uri}  ${body}
    ${result}           RequestsLibrary.Post On Session    alias=client    url=${uri}  json=${body}    expected_status=anything
    RETURN              ${result}

REST Put
    [Documentation]     Make a PUT call and return response as a dictionary
    [Arguments]         ${uri}  ${body}
    ${result}           RequestsLibrary.Put On Session    alias=client    url=${uri}  json=${body}
    RETURN              ${result}

REST Delete
    [Documentation]     Make a DELETE call and return response as a dictionary
    [Arguments]         ${uri}
    ${result}           RequestsLibrary.Delete On Session    alias=client    url=${uri}    expected_status=anything
    RETURN              ${result}
