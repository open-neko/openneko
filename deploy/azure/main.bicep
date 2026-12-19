targetScope = 'resourceGroup'

@description('The region of all resources.')
param location string = resourceGroup().location

@minLength(3)
@maxLength(12)
@description('The prefix of each resource name. Use lower-case letters, digits or hyphens.')
param namePrefix string = 'openneko'

@description('The OpenNeko release to run.')
param imageTag string = 'v7.3.2'

@description('Optional. Your own domain for OpenNeko, after you bind it to the web app. Empty uses the Container Apps address.')
param customDomain string = ''

@description('The registry folder that holds the OpenNeko images.')
param imageRepository string = 'ghcr.io/open-neko'

@description('Optional. The sha256 digest of each image: web, serve and cli. A digest pins the image, so a moved tag does not change it.')
param imageDigests object = {}

var suffix = uniqueString(resourceGroup().id)
var vaultName = take('${namePrefix}-${suffix}', 24)
var storageName = '${take(toLower(replace(namePrefix, '-', '')), 11)}${suffix}'
var postgresName = '${namePrefix}-pg-${suffix}'
var webName = '${namePrefix}-web'
var runnerName = '${namePrefix}-runner'
var dataName = '${namePrefix}-data'
var bucketContainer = 'openneko'
var graphjinConfig = '/config/graphjin/agentic.yml'
var agentRuns = '/var/lib/openneko/agent-runs'
var images = {
  web: contains(imageDigests, 'web') ? '${imageRepository}/neko-web@${imageDigests.web}' : '${imageRepository}/neko-web:${imageTag}'
  serve: contains(imageDigests, 'serve') ? '${imageRepository}/neko-serve@${imageDigests.serve}' : '${imageRepository}/neko-serve:${imageTag}'
  cli: contains(imageDigests, 'cli') ? '${imageRepository}/neko-cli@${imageDigests.cli}' : '${imageRepository}/neko-cli:${imageTag}'
}
var generatedSecrets = [
  'db-password'
  'secret-key'
  'tick-token'
  'setup-key'
  'runner-secret'
  'data-secret'
]
var secretsUser = subscriptionResourceId('Microsoft.Authorization/roleDefinitions', '4633458b-17de-408a-b874-0445c86b69e6')
var secretsOfficer = subscriptionResourceId('Microsoft.Authorization/roleDefinitions', 'b86a8fe4-44ce-4948-aee5-eccb2c155cd7')

resource logs 'Microsoft.OperationalInsights/workspaces@2023-09-01' = {
  name: '${namePrefix}-logs'
  location: location
  properties: {
    sku: {
      name: 'PerGB2018'
    }
    retentionInDays: 30
  }
}

resource vnet 'Microsoft.Network/virtualNetworks@2024-01-01' = {
  name: '${namePrefix}-net'
  location: location
  properties: {
    addressSpace: {
      addressPrefixes: [
        '10.50.0.0/16'
      ]
    }
    subnets: [
      {
        name: 'apps'
        properties: {
          addressPrefix: appsPrefix
          delegations: [
            {
              name: 'apps'
              properties: {
                serviceName: 'Microsoft.App/environments'
              }
            }
          ]
          serviceEndpoints: [
            {
              service: 'Microsoft.Storage'
            }
          ]
        }
      }
      {
        name: 'database'
        properties: {
          addressPrefix: '10.50.4.0/24'
          delegations: [
            {
              name: 'database'
              properties: {
                serviceName: 'Microsoft.DBforPostgreSQL/flexibleServers'
              }
            }
          ]
        }
      }
      {
        name: 'runner'
        properties: {
          addressPrefix: runnerPrefix
          delegations: [
            {
              name: 'runner'
              properties: {
                serviceName: 'Microsoft.App/environments'
              }
            }
          ]
          networkSecurityGroup: {
            id: runnerRules.id
          }
        }
      }
    ]
  }
}

var appsPrefix = '10.50.0.0/23'
var runnerPrefix = '10.50.6.0/24'

resource runnerRules 'Microsoft.Network/networkSecurityGroups@2024-01-01' = {
  name: '${namePrefix}-runner-rules'
  location: location
  properties: {
    securityRules: [
      {
        name: 'web-to-runner'
        properties: {
          priority: 100
          direction: 'Inbound'
          access: 'Allow'
          protocol: 'Tcp'
          sourceAddressPrefix: appsPrefix
          sourcePortRange: '*'
          destinationAddressPrefix: runnerPrefix
          destinationPortRange: '8095'
        }
      }
      {
        name: 'inside-runner-in'
        properties: {
          priority: 110
          direction: 'Inbound'
          access: 'Allow'
          protocol: '*'
          sourceAddressPrefix: runnerPrefix
          sourcePortRange: '*'
          destinationAddressPrefix: runnerPrefix
          destinationPortRange: '*'
        }
      }
      {
        name: 'no-other-network-in'
        properties: {
          priority: 4000
          direction: 'Inbound'
          access: 'Deny'
          protocol: '*'
          sourceAddressPrefix: 'VirtualNetwork'
          sourcePortRange: '*'
          destinationAddressPrefix: '*'
          destinationPortRange: '*'
        }
      }
      {
        name: 'inside-runner-out'
        properties: {
          priority: 100
          direction: 'Outbound'
          access: 'Allow'
          protocol: '*'
          sourceAddressPrefix: runnerPrefix
          sourcePortRange: '*'
          destinationAddressPrefix: runnerPrefix
          destinationPortRange: '*'
        }
      }
      {
        name: 'no-data-ports'
        properties: {
          priority: 200
          direction: 'Outbound'
          access: 'Deny'
          protocol: '*'
          sourceAddressPrefix: '*'
          sourcePortRange: '*'
          destinationAddressPrefix: '*'
          destinationPortRanges: [
            '5432'
            '8081'
            '8090'
          ]
        }
      }
      {
        name: 'no-other-network-out'
        properties: {
          priority: 210
          direction: 'Outbound'
          access: 'Deny'
          protocol: '*'
          sourceAddressPrefix: '*'
          sourcePortRange: '*'
          destinationAddressPrefix: 'VirtualNetwork'
          destinationPortRange: '*'
        }
      }
      {
        name: 'no-storage'
        properties: {
          priority: 220
          direction: 'Outbound'
          access: 'Deny'
          protocol: '*'
          sourceAddressPrefix: '*'
          sourcePortRange: '*'
          destinationAddressPrefix: 'Storage'
          destinationPortRange: '*'
        }
      }
      {
        name: 'no-key-vault'
        properties: {
          priority: 230
          direction: 'Outbound'
          access: 'Deny'
          protocol: '*'
          sourceAddressPrefix: '*'
          sourcePortRange: '*'
          destinationAddressPrefix: 'AzureKeyVault'
          destinationPortRange: '*'
        }
      }
    ]
  }
}

resource runnerSubnet 'Microsoft.Network/virtualNetworks/subnets@2024-01-01' existing = {
  parent: vnet
  name: 'runner'
}

resource appsSubnet 'Microsoft.Network/virtualNetworks/subnets@2024-01-01' existing = {
  parent: vnet
  name: 'apps'
}

resource databaseSubnet 'Microsoft.Network/virtualNetworks/subnets@2024-01-01' existing = {
  parent: vnet
  name: 'database'
}

resource databaseZone 'Microsoft.Network/privateDnsZones@2024-06-01' = {
  name: '${postgresName}.private.postgres.database.azure.com'
  location: 'global'
}

resource databaseZoneLink 'Microsoft.Network/privateDnsZones/virtualNetworkLinks@2024-06-01' = {
  parent: databaseZone
  name: 'openneko'
  location: 'global'
  properties: {
    registrationEnabled: false
    virtualNetwork: {
      id: vnet.id
    }
  }
}

resource webIdentity 'Microsoft.ManagedIdentity/userAssignedIdentities@2023-01-31' = {
  name: '${namePrefix}-web'
  location: location
}

resource dataIdentity 'Microsoft.ManagedIdentity/userAssignedIdentities@2023-01-31' = {
  name: '${namePrefix}-data'
  location: location
}

resource tickIdentity 'Microsoft.ManagedIdentity/userAssignedIdentities@2023-01-31' = {
  name: '${namePrefix}-tick'
  location: location
}

resource setupIdentity 'Microsoft.ManagedIdentity/userAssignedIdentities@2023-01-31' = {
  name: '${namePrefix}-setup'
  location: location
}

resource vault 'Microsoft.KeyVault/vaults@2023-07-01' = {
  name: vaultName
  location: location
  properties: {
    tenantId: subscription().tenantId
    sku: {
      family: 'A'
      name: 'standard'
    }
    enableRbacAuthorization: true
    enabledForTemplateDeployment: true
    enableSoftDelete: true
    softDeleteRetentionInDays: 7
  }
}

resource setupCanWriteSecrets 'Microsoft.Authorization/roleAssignments@2022-04-01' = {
  scope: vault
  name: guid(vault.id, setupIdentity.id, secretsOfficer)
  properties: {
    roleDefinitionId: secretsOfficer
    principalId: setupIdentity.properties.principalId
    principalType: 'ServicePrincipal'
  }
}

resource makeSecrets 'Microsoft.Resources/deploymentScripts@2023-08-01' = {
  name: '${namePrefix}-make-secrets'
  location: location
  kind: 'AzureCLI'
  identity: {
    type: 'UserAssigned'
    userAssignedIdentities: {
      '${setupIdentity.id}': {}
    }
  }
  properties: {
    azCliVersion: '2.61.0'
    timeout: 'PT20M'
    retentionInterval: 'PT1H'
    cleanupPreference: 'OnSuccess'
    environmentVariables: [
      {
        name: 'VAULT'
        value: vault.name
      }
      {
        name: 'NAMES'
        value: join(generatedSecrets, ' ')
      }
    ]
    scriptContent: '''
set -eu
for attempt in $(seq 1 30); do
  if az keyvault secret list --vault-name "$VAULT" --output none 2>/dev/null; then break; fi
  sleep 10
done
for name in $NAMES; do
  if ! az keyvault secret show --vault-name "$VAULT" --name "$name" --output none 2>/dev/null; then
    value=$(head -c 36 /dev/urandom | base64 | tr -d '/+=\n')
    az keyvault secret set --vault-name "$VAULT" --name "$name" --value "$value" --output none
  fi
done
'''
  }
  dependsOn: [
    setupCanWriteSecrets
  ]
}

resource vaultRef 'Microsoft.KeyVault/vaults@2023-07-01' existing = {
  name: vaultName
}

module postgres 'modules/postgres.bicep' = {
  name: 'openneko-postgres'
  params: {
    name: postgresName
    location: location
    subnetId: databaseSubnet.id
    privateDnsZoneId: databaseZone.id
    adminLogin: 'neko'
    adminPassword: vaultRef.getSecret('db-password')
  }
  dependsOn: [
    makeSecrets
    databaseZoneLink
  ]
}

resource storage 'Microsoft.Storage/storageAccounts@2023-05-01' = {
  name: storageName
  location: location
  kind: 'StorageV2'
  sku: {
    name: 'Standard_LRS'
  }
  properties: {
    accessTier: 'Hot'
    allowBlobPublicAccess: false
    allowSharedKeyAccess: true
    minimumTlsVersion: 'TLS1_2'
    supportsHttpsTrafficOnly: true
    networkAcls: {
      defaultAction: 'Deny'
      bypass: 'AzureServices'
      virtualNetworkRules: [
        {
          id: appsSubnet.id
          action: 'Allow'
        }
      ]
    }
  }
}

resource blobs 'Microsoft.Storage/storageAccounts/blobServices@2023-05-01' = {
  parent: storage
  name: 'default'
}

resource bucket 'Microsoft.Storage/storageAccounts/blobServices/containers@2023-05-01' = {
  parent: blobs
  name: bucketContainer
  properties: {
    publicAccess: 'None'
  }
}

resource storageKey 'Microsoft.KeyVault/vaults/secrets@2023-07-01' = {
  parent: vault
  name: 'storage-key'
  properties: {
    value: storage.listKeys().keys[0].value
  }
}

var secretReaders = {
  'db-password': ['web', 'data']
  'secret-key': ['web', 'data']
  'tick-token': ['web', 'tick']
  'setup-key': ['web']
  'runner-secret': ['web']
  'data-secret': ['web', 'data']
  'storage-key': ['web', 'data']
}
var vaultSecretNames = concat(generatedSecrets, ['storage-key'])
var secretGrants = flatten(map(items(secretReaders), item => map(item.value, role => {
  secret: item.key
  role: role
})))

resource secretRefs 'Microsoft.KeyVault/vaults/secrets@2023-07-01' existing = [for name in vaultSecretNames: {
  parent: vault
  name: name
}]

resource readSecrets 'Microsoft.Authorization/roleAssignments@2022-04-01' = [for grant in secretGrants: {
  scope: secretRefs[indexOf(vaultSecretNames, grant.secret)]
  name: guid(vault.id, grant.secret, grant.role, secretsUser)
  properties: {
    roleDefinitionId: secretsUser
    principalId: grant.role == 'web' ? webIdentity.properties.principalId : grant.role == 'data' ? dataIdentity.properties.principalId : tickIdentity.properties.principalId
    principalType: 'ServicePrincipal'
  }
  dependsOn: [
    makeSecrets
    storageKey
  ]
}]

resource environment 'Microsoft.App/managedEnvironments@2024-03-01' = {
  name: '${namePrefix}-env'
  location: location
  properties: {
    appLogsConfiguration: {
      destination: 'log-analytics'
      logAnalyticsConfiguration: {
        customerId: logs.properties.customerId
        sharedKey: logs.listKeys().primarySharedKey
      }
    }
    vnetConfiguration: {
      infrastructureSubnetId: appsSubnet.id
      internal: false
    }
    workloadProfiles: [
      {
        name: 'Consumption'
        workloadProfileType: 'Consumption'
      }
    ]
  }
}

resource runnerEnvironment 'Microsoft.App/managedEnvironments@2024-03-01' = {
  name: '${namePrefix}-runner-env'
  location: location
  properties: {
    appLogsConfiguration: {
      destination: 'log-analytics'
      logAnalyticsConfiguration: {
        customerId: logs.properties.customerId
        sharedKey: logs.listKeys().primarySharedKey
      }
    }
    vnetConfiguration: {
      infrastructureSubnetId: runnerSubnet.id
      internal: true
    }
    workloadProfiles: [
      {
        name: 'Consumption'
        workloadProfileType: 'Consumption'
      }
    ]
  }
}

module runnerDns 'modules/runnerdns.bicep' = {
  name: 'openneko-runner-dns'
  params: {
    zoneName: runnerEnvironment.properties.defaultDomain
    staticIp: runnerEnvironment.properties.staticIp
    vnetId: vnet.id
  }
}

var runnerUrl = 'http://${runnerName}.${runnerEnvironment.properties.defaultDomain}:8095'

var appUrl = 'https://${webName}.${environment.properties.defaultDomain}'
var publicUrl = empty(customDomain) ? appUrl : 'https://${customDomain}'
var blobEndpoint = 'https://${storage.name}.blob.${az.environment().suffixes.storage}'

func vaultSecret(vaultUri string, name string, identity string) object => {
  name: name
  keyVaultUrl: '${vaultUri}secrets/${name}'
  identity: identity
}

var dbEnv = [
  {
    name: 'NEKO_PG_HOST'
    value: postgres.outputs.fqdn
  }
  {
    name: 'NEKO_PG_PORT'
    value: '5432'
  }
  {
    name: 'NEKO_PG_USER'
    value: 'neko'
  }
  {
    name: 'NEKO_PG_DATABASE'
    value: postgres.outputs.databaseName
  }
  {
    name: 'NEKO_PG_SSLMODE'
    value: 'require'
  }
  {
    name: 'NEKO_PG_PASSWORD'
    secretRef: 'db-password'
  }
  {
    name: 'OPENNEKO_SECRET_KEY'
    secretRef: 'secret-key'
  }
]

var stateEnv = [
  {
    name: 'OPENNEKO_STATE_STORE'
    value: 'shared'
  }
  {
    name: 'OPENNEKO_STATE_BUCKET'
    value: 'az://${bucketContainer}/state'
  }
  {
    name: 'OPENNEKO_STATE_BUCKET_ENDPOINT'
    value: blobEndpoint
  }
  {
    name: 'OPENNEKO_STATE_BUCKET_KEY_ID'
    value: storage.name
  }
  {
    name: 'OPENNEKO_STATE_BUCKET_SECRET'
    secretRef: 'storage-key'
  }
]

var migrateContainer = {
  name: 'migrate'
  image: images.cli
  args: [
    'migrate'
  ]
  env: dbEnv
  resources: {
    cpu: json('0.5')
    memory: '1Gi'
  }
}

resource web 'Microsoft.App/containerApps@2024-03-01' = {
  name: webName
  location: location
  identity: {
    type: 'UserAssigned'
    userAssignedIdentities: {
      '${webIdentity.id}': {}
    }
  }
  properties: {
    environmentId: environment.id
    workloadProfileName: 'Consumption'
    configuration: {
      activeRevisionsMode: 'Single'
      ingress: {
        external: true
        targetPort: 8080
        transport: 'auto'
        allowInsecure: false
      }
      secrets: [
        vaultSecret(vault.properties.vaultUri, 'db-password', webIdentity.id)
        vaultSecret(vault.properties.vaultUri, 'secret-key', webIdentity.id)
        vaultSecret(vault.properties.vaultUri, 'tick-token', webIdentity.id)
        vaultSecret(vault.properties.vaultUri, 'setup-key', webIdentity.id)
        vaultSecret(vault.properties.vaultUri, 'runner-secret', webIdentity.id)
        vaultSecret(vault.properties.vaultUri, 'data-secret', webIdentity.id)
        vaultSecret(vault.properties.vaultUri, 'storage-key', webIdentity.id)
      ]
    }
    template: {
      terminationGracePeriodSeconds: 30
      initContainers: [
        migrateContainer
      ]
      containers: [
        {
          name: 'web'
          image: images.web
          resources: {
            cpu: json('1')
            memory: '2Gi'
          }
          probes: [
            {
              type: 'Startup'
              httpGet: {
                path: '/readyz'
                port: 8080
              }
              periodSeconds: 5
              timeoutSeconds: 3
              failureThreshold: 60
            }
            {
              type: 'Readiness'
              httpGet: {
                path: '/readyz'
                port: 8080
              }
              periodSeconds: 10
              timeoutSeconds: 3
              failureThreshold: 3
            }
          ]
          env: concat(dbEnv, stateEnv, [
            {
              name: 'OPENNEKO_INSTALL_KIND'
              value: 'azure-marketplace'
            }
            {
              name: 'OPENNEKO_SCHEDULER'
              value: 'external'
            }
            {
              name: 'OPENNEKO_WEB_JOBS'
              value: 'true'
            }
            {
              name: 'OPENNEKO_PUBLIC_URL'
              value: publicUrl
            }
            {
              name: 'OPENNEKO_JOBS_WAKE_TOKEN'
              secretRef: 'tick-token'
            }
            {
              name: 'OPENNEKO_SETUP_KEY'
              secretRef: 'setup-key'
            }
            {
              name: 'OPENNEKO_RUNNER_URL'
              value: runnerUrl
            }
            {
              name: 'OPENNEKO_RUNNER_SECRET'
              secretRef: 'runner-secret'
            }
            {
              name: 'OPENNEKO_SERVE_URL'
              value: 'http://${dataName}:8090'
            }
            {
              name: 'OPENNEKO_BUILTIN_GRAPHJIN_URL'
              value: 'http://${dataName}:8081'
            }
            {
              name: 'OPENNEKO_DATA_SECRET'
              secretRef: 'data-secret'
            }
            {
              name: 'OPENNEKO_GRAPHJIN_CONFIG'
              value: graphjinConfig
            }
          ])
        }
      ]
      scale: {
        minReplicas: 1
        maxReplicas: 1
      }
    }
  }
  dependsOn: [
    readSecrets
    data
    runner
    runnerDns
  ]
}

module runner 'modules/runner.bicep' = {
  name: 'openneko-runner'
  params: {
    name: runnerName
    location: location
    environmentId: runnerEnvironment.id
    image: images.serve
    agentRuns: agentRuns
    runnerSecret: vaultRef.getSecret('runner-secret')
  }
  dependsOn: [
    makeSecrets
  ]
}

resource data 'Microsoft.App/containerApps@2024-03-01' = {
  name: dataName
  location: location
  identity: {
    type: 'UserAssigned'
    userAssignedIdentities: {
      '${dataIdentity.id}': {}
    }
  }
  properties: {
    environmentId: environment.id
    workloadProfileName: 'Consumption'
    configuration: {
      activeRevisionsMode: 'Single'
      ingress: {
        external: false
        transport: 'tcp'
        targetPort: 8090
        exposedPort: 8090
        additionalPortMappings: [
          {
            external: false
            targetPort: 8081
            exposedPort: 8081
          }
        ]
      }
      secrets: [
        vaultSecret(vault.properties.vaultUri, 'db-password', dataIdentity.id)
        vaultSecret(vault.properties.vaultUri, 'secret-key', dataIdentity.id)
        vaultSecret(vault.properties.vaultUri, 'data-secret', dataIdentity.id)
        vaultSecret(vault.properties.vaultUri, 'storage-key', dataIdentity.id)
      ]
    }
    template: {
      terminationGracePeriodSeconds: 30
      volumes: [
        {
          name: 'credentials'
          storageType: 'EmptyDir'
        }
      ]
      initContainers: [
        migrateContainer
        {
          name: 'serve-init'
          image: images.serve
          args: [
            'serve-init'
            '--dir'
            '/credentials'
          ]
          resources: {
            cpu: json('0.5')
            memory: '1Gi'
          }
          volumeMounts: [
            {
              volumeName: 'credentials'
              mountPath: '/credentials'
            }
          ]
          env: concat(dbEnv, stateEnv, [
            {
              name: 'XDG_CONFIG_HOME'
              value: '/config'
            }
            {
              name: 'OPENNEKO_GRAPHJIN_CONFIG'
              value: graphjinConfig
            }
          ])
        }
      ]
      containers: [
        {
          name: 'serve'
          image: images.serve
          args: [
            'serve'
          ]
          resources: {
            cpu: json('1')
            memory: '2Gi'
          }
          volumeMounts: [
            {
              volumeName: 'credentials'
              mountPath: '/credentials'
            }
          ]
          env: concat(stateEnv, [
            {
              name: 'OPENNEKO_SERVE_CREDENTIALS'
              value: '/credentials'
            }
            {
              name: 'OPENNEKO_SERVE_ADDR'
              value: '0.0.0.0:8090'
            }
            {
              name: 'OPENNEKO_GRAPHJIN_CONFIG'
              value: graphjinConfig
            }
            {
              name: 'OPENNEKO_GRAPHJIN_ADDR'
              value: '0.0.0.0:8081'
            }
            {
              name: 'OPENNEKO_DATA_SECRET'
              secretRef: 'data-secret'
            }
            {
              name: 'OPENNEKO_FILES_BUCKET'
              value: 'az://${bucketContainer}/files'
            }
            {
              name: 'OPENNEKO_FILES_BUCKET_ENDPOINT'
              value: blobEndpoint
            }
            {
              name: 'OPENNEKO_FILES_BUCKET_KEY_ID'
              value: storage.name
            }
            {
              name: 'OPENNEKO_FILES_BUCKET_SECRET'
              secretRef: 'storage-key'
            }
          ])
        }
      ]
      scale: {
        minReplicas: 1
        maxReplicas: 1
      }
    }
  }
  dependsOn: [
    readSecrets
    bucket
  ]
}

resource tick 'Microsoft.App/jobs@2024-03-01' = {
  name: '${namePrefix}-tick'
  location: location
  identity: {
    type: 'UserAssigned'
    userAssignedIdentities: {
      '${tickIdentity.id}': {}
    }
  }
  properties: {
    environmentId: environment.id
    workloadProfileName: 'Consumption'
    configuration: {
      triggerType: 'Schedule'
      replicaTimeout: 120
      replicaRetryLimit: 0
      scheduleTriggerConfig: {
        cronExpression: '* * * * *'
        parallelism: 1
        replicaCompletionCount: 1
      }
      secrets: [
        vaultSecret(vault.properties.vaultUri, 'tick-token', tickIdentity.id)
      ]
    }
    template: {
      containers: [
        {
          name: 'tick'
          image: images.web
          command: [
            '/bin/sh'
            '-c'
            'curl -fsS --max-time 100 -X POST -H "Authorization: Bearer $OPENNEKO_JOBS_WAKE_TOKEN" "$TICK_URL"'
          ]
          resources: {
            cpu: json('0.25')
            memory: '0.5Gi'
          }
          env: [
            {
              name: 'OPENNEKO_JOBS_WAKE_TOKEN'
              secretRef: 'tick-token'
            }
            {
              name: 'TICK_URL'
              value: '${appUrl}/internal/tick?wait=false'
            }
          ]
        }
      ]
    }
  }
  dependsOn: [
    readSecrets
    web
  ]
}

output url string = publicUrl
output appUrl string = appUrl
output customDomainVerificationId string = environment.properties.customDomainConfiguration.customDomainVerificationId
output keyVault string = vault.name
output setupKeyCommand string = 'az keyvault secret show --vault-name ${vault.name} --name setup-key --query value --output tsv'
output databaseServer string = postgresName
output storageAccount string = storage.name
