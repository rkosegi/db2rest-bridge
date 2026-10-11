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
Documentation           Transaction test suite

*** Variables ***
${SUITE_ID}             tx
${DDL_CREATE}           systemtests/data/create-geo.sql
${DDL_DROP}             systemtests/data/drop-geo.sql
${TX_CONFIG}            systemtests/data/tx-config.yaml

*** Keywords ***
Setup
    [Documentation]             Setup this suite
    Builtin.Log                 Setting up suite
    Builtin.Set Suite Variable  ${APP_CONFIG}   .cache/systemtests/config-${SUITE_ID}.yaml
    OperatingSystem.Remove Files    ${APP_CONFIG}
    ${dsn}                      Db2rest.Make DSN    ${MYSQL_APP_USER}    ${MYSQL_APP_PASS}     ${MYSQL_HOST}   ${MYSQL_DB}
    ${baseConfig}               Db2rest.Create Config   demo  ${dsn}
    # enables transactions (templates and arbitrary) on backend and defines templates used by test cases
    ${extra}                    Builtin.Evaluate    yaml.safe_load(open($TX_CONFIG))    modules=yaml
    ${config}                   Db2rest.Merge Recursive     ${baseConfig}   ${extra}
    Db2rest.Write To Yaml       ${APP_CONFIG}   ${config}
    Db2rest.Init Session
    Db2rest.Run Server          .cache/systemtests    .cache/cov/it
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

Create Country With Cities
    [Documentation]     Create country with given number of cities, return ID of country
    [Arguments]         ${name}    ${cities}=2
    &{country}          Builtin.Create Dictionary    name=${name}    size=${1000}
    ${created}          Db2rest.Create Item    demo    country    ${country}
    FOR    ${i}    IN RANGE    ${cities}
        &{city}         Builtin.Create Dictionary    name=${name}-city-${i}    country_id=${created}[id]
        Db2rest.Create Item    demo    city    ${city}
    END
    RETURN              ${created}[id]

*** Test Cases ***
Transaction Template Commits All Operations
    [Documentation]     All operations of template are applied
    ${id}               Create Country With Cities    TxCommit    3
    &{vars}             Builtin.Create Dictionary    id=${id}
    Db2rest.Execute Transaction Template    demo    delete_country_with_cities    ${vars}
    ${cities}           Db2rest.Count Items With Predicate    demo    city    country_id    ${id}
    Builtin.Should Be Equal As Integers    ${cities}    0
    ${countries}        Db2rest.Count Items With Predicate    demo    country    id    ${id}
    Builtin.Should Be Equal As Integers    ${countries}    0

Failed Transaction Template Is Rolled Back
    [Documentation]     City is created by 1st operation, but 2nd operation violates foreign key,
    ...                 so whole transaction must be rolled back
    ${id}               Create Country With Cities    TxRollback    1
    &{vars}             Builtin.Create Dictionary    id=${id}    city=ShouldNotExist
    Db2rest.Execute Transaction Template    demo    add_city_and_delete_country    ${vars}    409
    ${cities}           Db2rest.Count Items With Predicate    demo    city    country_id    ${id}
    Builtin.Should Be Equal As Integers    ${cities}    1
    ${ghost}            Db2rest.Count Items With Predicate    demo    city    name    ShouldNotExist
    Builtin.Should Be Equal As Integers    ${ghost}    0
    ${countries}        Db2rest.Count Items With Predicate    demo    country    id    ${id}
    Builtin.Should Be Equal As Integers    ${countries}    1

Transaction Template Updates Entity
    [Documentation]     UPDATE operation renders object from variables
    ${id}               Create Country With Cities    TxUpdate    0
    &{vars}             Builtin.Create Dictionary    id=${id}    name=TxUpdated
    Db2rest.Execute Transaction Template    demo    rename_country    ${vars}
    ${country}          Db2rest.Get Item By Id    demo    country    ${id}
    Builtin.Should Be Equal    ${country}[name]    TxUpdated

Transaction Template Rejects Invalid Variables
    [Documentation]     Missing/undeclared variables are rejected before anything is sent to database
    &{empty}            Builtin.Create Dictionary
    Db2rest.Execute Transaction Template    demo    delete_country_with_cities    ${empty}    400
    &{undeclared}       Builtin.Create Dictionary    id=${1}    other=${2}
    Db2rest.Execute Transaction Template    demo    delete_country_with_cities    ${undeclared}    400

Unknown Transaction Template Is Not Found
    &{empty}            Builtin.Create Dictionary
    Db2rest.Execute Transaction Template    demo    no_such_template    ${empty}    404

Variable Can Not Inject SQL
    [Documentation]     Variable values are bound as parameters, so quoting tricks have no effect
    ${id}               Create Country With Cities    TxInject    1
    &{vars}             Builtin.Create Dictionary    id=0' OR '1'='1
    Db2rest.Execute Transaction Template    demo    delete_country_with_cities    ${vars}
    ${countries}        Db2rest.Count Items With Predicate    demo    country    id    ${id}
    Builtin.Should Be Equal As Integers    ${countries}    1

Arbitrary Transaction Commits All Operations
    [Documentation]     Transaction defined by caller is applied atomically
    ${expr}             Builtin.Catenate    {
    ...    'vars': {'name': 'TxArbitrary'},
    ...    'operations': [
    ...        {'type': 'CREATE', 'entity': 'country', 'object': {'id': 900001, 'name': '{{ .name }}', 'size': 1}},
    ...        {'type': 'CREATE', 'entity': 'city', 'object': {'country_id': 900001, 'name': 'TxArbitraryCity'}}]}
    ${tx}               Builtin.Evaluate    ${expr}
    Db2rest.Execute Transaction    demo    ${tx}
    ${cities}           Db2rest.Count Items With Predicate    demo    city    country_id    900001
    Builtin.Should Be Equal As Integers    ${cities}    1

Arbitrary Transaction Is Rolled Back On Error
    [Documentation]     2nd operation references non-existent country, so 1st operation must be rolled back
    ${expr}             Builtin.Catenate    {
    ...    'operations': [
    ...        {'type': 'CREATE', 'entity': 'country', 'object': {'id': 900002, 'name': 'TxArbitraryRb', 'size': 1}},
    ...        {'type': 'CREATE', 'entity': 'city', 'object': {'country_id': 999999999, 'name': 'Orphan'}}]}
    ${tx}               Builtin.Evaluate    ${expr}
    Db2rest.Execute Transaction    demo    ${tx}    409
    ${countries}        Db2rest.Count Items With Predicate    demo    country    id    900002
    Builtin.Should Be Equal As Integers    ${countries}    0
