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
Documentation           Miscellaneous test suite

*** Variables ***
${SUITE_ID}             misc
${DDL_CREATE}           systemtests/data/create-geo.sql
${DDL_DROP}             systemtests/data/drop-geo.sql

*** Keywords ***
Setup
    [Documentation]             Setup this suite
    Builtin.Log                 Setting up suite
    Builtin.Set Suite Variable  ${APP_CONFIG}   .cache/systemtests/config-${SUITE_ID}.yaml
    Builtin.Log Variables
    OperatingSystem.Remove Files    ${APP_CONFIG}
    Builtin.Log                 Creating config
    ${dsn}                      Db2rest.Make DSN    ${MYSQL_APP_USER}    ${MYSQL_APP_PASS}     ${MYSQL_HOST}   ${MYSQL_DB}
    ${continentsConfig}         Builtin.Create Dictionary   page_size_limit=${5}
    ${countriesConfig}          Builtin.Create Dictionary   page_size_limit=${25}
    ${entitiesConfig}           Builtin.Create Dictionary   continent=${continentsConfig}   country=${countriesConfig}
    ${demoConfig}               Builtin.Create Dictionary   entities=${entitiesConfig}    page_size_limit=${10}
    ${backends}                 Builtin.Create Dictionary   demo=${demoConfig}
    ${extra}                    Builtin.Create Dictionary   backends=${backends}
    ${baseConfig}               Db2rest.Create Config   demo  ${dsn}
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
    Builtin.Log Variables


*** Test Cases ***
Verify entities exists in the backend
    [Documentation]         Check if all necessary entities are present in the backend
    ${entities}             db2rest.List Entities     ${MYSQL_DB}
    Builtin.Should Contain  ${entities}     country
    Builtin.Should Contain  ${entities}     city

Verify Page Size Limit Does Not Apply When Unspecified By Caller
    ${items}                List Simple     demo    country
    ${size}                 Builtin.Get Length    ${items['data']}
    Builtin.Should Be Equal As Integers      ${size}   20

Verify Page Size Limit Apply For Entity Override When Overridden
    ${items}                Db2rest.List Items With Predicate     demo    country  name    %   LIKE    0   25
    ${size}                 Builtin.Get Length    ${items['data']}
    Builtin.Should Be Equal As Integers      ${size}   25

Verify Page Size Limit Not Exceeded For Entity
    ${items}                Db2rest.List Items With Predicate     demo    country  name    %   LIKE    0   50
    ${size}                 Builtin.Get Length    ${items['data']}
    Builtin.Should Be Equal As Integers      ${size}   25

Verify Page Size Limit Apply For Backend Override
    [Documentation]
    ${items}                List Simple     demo    city
    ${size}                 Builtin.Get Length    ${items['data']}
    Builtin.Should Be Equal As Integers      ${size}   10

Verify User Supplied Limit Takes Over
    [Documentation]
    ${items}                Db2rest.List Items With Predicate     demo    city  name    %   LIKE    0   1
    ${size}                 Builtin.Get Length    ${items['data']}
    Builtin.Should Be Equal As Integers      ${size}   1
