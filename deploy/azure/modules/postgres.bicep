@description('The server name.')
param name string

@description('The region of the server.')
param location string

@description('The subnet for the server. It must be delegated to PostgreSQL flexible servers.')
param subnetId string

@description('The private DNS zone of the server.')
param privateDnsZoneId string

@description('The administrator login.')
param adminLogin string

@secure()
@description('The administrator password.')
param adminPassword string

resource server 'Microsoft.DBforPostgreSQL/flexibleServers@2024-08-01' = {
  name: name
  location: location
  sku: {
    name: 'Standard_B2s'
    tier: 'Burstable'
  }
  properties: {
    version: '16'
    administratorLogin: adminLogin
    administratorLoginPassword: adminPassword
    authConfig: {
      passwordAuth: 'Enabled'
      activeDirectoryAuth: 'Disabled'
    }
    storage: {
      storageSizeGB: 32
      autoGrow: 'Enabled'
    }
    backup: {
      backupRetentionDays: 7
      geoRedundantBackup: 'Disabled'
    }
    highAvailability: {
      mode: 'Disabled'
    }
    network: {
      delegatedSubnetResourceId: subnetId
      privateDnsZoneArmResourceId: privateDnsZoneId
      publicNetworkAccess: 'Disabled'
    }
  }
}

resource extensions 'Microsoft.DBforPostgreSQL/flexibleServers/configurations@2024-08-01' = {
  parent: server
  name: 'azure.extensions'
  properties: {
    value: 'VECTOR'
    source: 'user-override'
  }
}

resource database 'Microsoft.DBforPostgreSQL/flexibleServers/databases@2024-08-01' = {
  parent: server
  name: 'neko'
  properties: {
    charset: 'UTF8'
    collation: 'en_US.utf8'
  }
  dependsOn: [
    extensions
  ]
}

resource lock 'Microsoft.Authorization/locks@2020-05-01' = {
  scope: server
  name: 'openneko-database'
  properties: {
    level: 'CanNotDelete'
    notes: 'Remove this lock before you delete the OpenNeko database.'
  }
}

output fqdn string = server.properties.fullyQualifiedDomainName
output databaseName string = database.name
