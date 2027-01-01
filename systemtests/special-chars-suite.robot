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
Resource                variables/common.robot
Resource                libraries/mysql.robot
Resource                libraries/db2rest.robot
Suite Setup             Setup
Suite Teardown          Teardown
Documentation           Handling of values with special characters (issue #174).
...                     Values that need to be URL-encoded (such as '/' sent as %2F) are used as entity IDs (path segment)
...                     and in filters (query string), both through REST API and CLI client.

*** Variables ***
${SUITE_ID}             special-chars
${DDL_CREATE}           systemtests/data/create-files.sql
${DDL_DROP}             systemtests/data/drop-files.sql
${VALUES_FILE}          systemtests/data/special-values.yaml

*** Keywords ***
Setup
    [Documentation]             Setup this suite
    Builtin.Set Suite Variable  ${APP_CONFIG}   .cache/systemtests/config-${SUITE_ID}.yaml
    OperatingSystem.Remove Files    ${APP_CONFIG}
    ${dsn}                      Db2rest.Make DSN    ${MYSQL_APP_USER}    ${MYSQL_APP_PASS}     ${MYSQL_HOST}   ${MYSQL_DB}
    ${defaultClientProfile}     Builtin.Create Dictionary   url=http://127.0.0.1:22001/api/v1
    ${clientProfiles}           Builtin.Create Dictionary   default=${defaultClientProfile}
    ${extra}                    Builtin.Create Dictionary   active_client_profile=default    client_profiles=${clientProfiles}
    ${baseConfig}               Db2rest.Create Config   demo  ${dsn}
    ${config}                   Db2rest.Merge Recursive     ${baseConfig}   ${extra}
    Db2rest.Write To Yaml       ${APP_CONFIG}   ${config}
    ${values}                   Builtin.Evaluate    yaml.safe_load(open($VALUES_FILE))    modules=yaml
    Builtin.Set Suite Variable  @{VALUES}    @{values}
    Db2rest.Init Session
    Db2rest.Run Server          .cache/systemtests  .cache/cov/it
    MySQL.Write Config          ${MYSQL_CNF_FILE}     ${MYSQL_HOST}   ${MYSQL_DDL_USER}     ${MYSQL_DDL_PASS}   ${MYSQL_DB}
    MySQL.Run client            ${MYSQL_CNF_FILE}     ${DDL_DROP}     drop
    MySQL.Run client            ${MYSQL_CNF_FILE}     ${DDL_CREATE}     create
    Builtin.Sleep               1s
    Db2rest.Wait For Server

Teardown
    [Documentation]             Tear down this suite
    MySQL.Run client            ${MYSQL_CNF_FILE}     ${DDL_DROP}   delete
    Process.Terminate Process    Server
    Process.Terminate All Processes    kill=True
    RequestsLibrary.Delete All Sessions

Create File
    [Documentation]     Create item where both ID and filename are set to given value
    [Arguments]         ${value}
    &{item}             Builtin.Create Dictionary    id=${value}    filename=${value}
    ${created}          Db2rest.Create Item    demo    file    ${item}
    Builtin.Should Be Equal    ${created}[id]    ${value}

Filename Filter
    [Documentation]     JSON filter that matches given filename
    [Arguments]         ${value}
    &{simple}           Builtin.Create Dictionary    name=filename    op==    val=${value}
    &{filter}           Builtin.Create Dictionary    simple=${simple}
    ${str}              JSONLibrary.Convert Json To String    ${filter}
    RETURN              ${str}

*** Test Cases ***
REST API Handles Special Characters In ID
    [Documentation]     Item is reachable by its URL-encoded ID for every operation (GET, HEAD, PUT, DELETE)
    FOR    ${value}    IN    @{VALUES}
        Create File    ${value}
        Db2rest.Exist Item By Id    demo    file    ${value}
        ${item}             Db2rest.Get Item By Id    demo    file    ${value}
        Builtin.Should Be Equal    ${item}[id]    ${value}
        Builtin.Should Be Equal    ${item}[filename]    ${value}
        &{patch}            Builtin.Create Dictionary    filename=${value}/new
        Db2rest.Update Item By Id    demo    file    ${value}    ${patch}
        ${item}             Db2rest.Get Item By Id    demo    file    ${value}
        Builtin.Should Be Equal    ${item}[filename]    ${value}/new
        Db2rest.Delete Item By Id    demo    file    ${value}
        Builtin.Run Keyword And Expect Error    *404*    Db2rest.Get Item By Id    demo    file    ${value}
    END

REST API Handles Special Characters In Filter
    [Documentation]     Value with special characters in URL-encoded filter matches exactly one item
    FOR    ${value}    IN    @{VALUES}
        Create File    ${value}
    END
    ${total}            Builtin.Get Length    ${VALUES}
    ${all}              Db2rest.List Simple    demo    file
    Builtin.Should Be Equal As Integers    ${all}[total_count]    ${total}
    FOR    ${value}    IN    @{VALUES}
        ${result}           Db2rest.List Items With Predicate    demo    file    filename    ${value}
        Builtin.Should Be Equal As Integers    ${result}[total_count]    1
        Builtin.Should Be Equal    ${result}[data][0][id]    ${value}
    END
    [Teardown]          Db2rest.Delete Items With Predicate    demo    file    id    ${EMPTY}    <>

CLI Client Handles Special Characters
    [Documentation]     CLI client gets item by ID and lists items by filter, for every value
    FOR    ${value}    IN    @{VALUES}
        Create File    ${value}
    END
    FOR    ${value}    IN    @{VALUES}
        ${out}              Db2rest.Run CLI With Arguments    get    get    --backend    demo    --entity    file    --id    ${value}
        ${item}             JSONLibrary.Convert String To Json    ${out}
        Builtin.Should Be Equal    ${item}[id]    ${value}
        Builtin.Should Be Equal    ${item}[filename]    ${value}
        ${filter}           Filename Filter    ${value}
        ${out}              Db2rest.Run CLI With Arguments    list    list    --backend    demo    --entity    file
        ...                 --filter    ${filter}
        ${result}           JSONLibrary.Convert String To Json    ${out}
        Builtin.Should Be Equal As Integers    ${result}[total_count]    1
        Builtin.Should Be Equal    ${result}[data][0][id]    ${value}
    END
    [Teardown]          Db2rest.Delete Items With Predicate    demo    file    id    ${EMPTY}    <>

CLI Client Fails For Missing Item
    [Documentation]     CLI client exits with non-zero code when item with such ID does not exist
    Db2rest.Run CLI With Arguments    get-missing    get    --backend    demo    --entity    file    --id    /no/such/file    rc=2
